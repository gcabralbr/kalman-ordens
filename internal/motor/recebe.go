package motor

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"gammaquant.com.br/kalman-ordens/internal/dominio"
	"gammaquant.com.br/kalman-ordens/internal/metricas"
	"gammaquant.com.br/kalman-ordens/internal/preco"
	"gammaquant.com.br/kalman-ordens/internal/repo"
	"gammaquant.com.br/kalman-ordens/pnt"
)

var timeZero time.Time

func ehNosso(cl string) bool { return strings.HasPrefix(cl, "KM-") }

func (m *Motor) processar(msg pnt.Mensagem) {
	m.observarBolsa(msg) // disjuntor de bolsa indisponível (SPEC v1.10 §9)
	m.observarTunel(msg) // túnel de preço do PnT (v1.13)
	switch msg.Tipo {
	case "8":
		m.execReport(msg)
	case "9":
		m.cancelRejeitado(msg)
	case "j":
		m.businessReject(msg)
	default:
		slog.Debug("mensagem ignorada", "tipo", msg.Tipo)
	}
}

// observarTunel (v1.13): toda mensagem do PnT com "tunnel" no 58 conta (métrica tunel_total) e vira
// evento TUNNEL com o preço da ordem e o mercado do instante. "ignored tunnel lim: X" (a ordem com
// 20864=Y; PT 2025) é "ignorado"; qualquer outro texto é "recusa". Recusa de entrada: alerta
// TUNNEL_RECUSA_ENTRADA (a primeira recusa falsa liga IGNORE_TUNNEL_ENTRADA).
func (m *Motor) observarTunel(msg pnt.Mensagem) {
	texto := msg.Texto(58)
	baixo := strings.ToLower(texto)
	if !strings.Contains(baixo, "tunnel") {
		return
	}
	tipo := "recusa"
	if strings.Contains(baixo, "ignored tunnel") {
		tipo = "ignorado"
	}
	o := m.localizar(msg.Texto(37), msg.Texto(11), msg.Texto(41))
	papel := "?"
	var op *operacao
	var precoOrdem int64
	if o != nil {
		papel, op, precoOrdem = nomePapel(o.Papel), m.donoDa[o], o.Preco
	}
	metricas.Tunel.Inc(papel, tipo)
	d := map[string]any{"papel": papel, "tipo": tipo, "texto": texto, "msgtype": msg.Tipo, "clordid": msg.Texto(11), "preco_ordem": precoOrdem}
	if l := m.precos.Ler(); l.Situacao == preco.OK {
		d["ultimo"], d["bid"], d["ask"] = l.Preco, l.Bid, l.Ask
	}
	slog.Warn("túnel de preço do PnT", "papel", papel, "tipo", tipo, "texto", texto, "clordid", msg.Texto(11))
	m.publicar("TUNNEL", op, d)
	if o != nil && o.Papel == dominio.Entrada && tipo == "recusa" {
		id := int64(0)
		if op != nil {
			id = op.OperacaoID
		}
		m.al.Emitir("TUNNEL_RECUSA_ENTRADA", "", fmt.Sprintf("entrada %s recusada pelo túnel de preço do PnT: %s (preço da ordem %d)", msg.Texto(11), texto, precoOrdem), id)
	}
}

func (m *Motor) registrarRecebida(o *ordem, msg pnt.Mensagem) bool {
	return m.registrarRecebidaEm(o, msg, m.agora())
}

// registrarRecebidaEm: com o horário de chegada (as respostas do mass status só são gravadas na
// conciliação, segundos depois de chegarem).
func (m *Motor) registrarRecebidaEm(o *ordem, msg pnt.Mensagem, em time.Time) bool {
	ev := repo.EventoFIX{
		Direcao: "REC", MsgType: msg.Tipo, ExecType: msg.Texto(150), OrdStatus: msg.Texto(39),
		ClOrdID: msg.Texto(11), OrderID: msg.Texto(37), ExecID: msg.Texto(17), Texto: msg.Texto(58),
		Bruta: msg.Bruta, Em: em,
	}
	for _, t := range []int{103, 102, 380, 373} {
		if v := msg.Texto(t); v != "" {
			ev.Codigo = v
			break
		}
	}
	if q, ok := msg.Inteiro(32); ok {
		ev.LastQty = &q
	}
	if q, ok := msg.Inteiro(14); ok {
		ev.CumQty = &q
	}
	if d, ok := msg.Decimal(31); ok {
		ev.LastPx = &d
	}
	if d, ok := msg.Decimal(6); ok {
		ev.AvgPx = &d
	}
	if o != nil {
		ev.OrdemID, ev.Modulo = o.ID, o.Modulo
	}
	// v1.10 B: o fill repetido (mesmo 37 e 17: reenvio, mass status) é descartado em memória; a
	// chave única do banco fica de rede
	if ev.OrderID != "" && ev.ExecID != "" {
		k := repo.ChaveFill(ev.OrderID, ev.ExecID)
		if m.execVistos[k] {
			return false
		}
		m.execVistos[k] = true
	}
	m.v.eventos = append(m.v.eventos, ev)
	return true
}

func (m *Motor) execReport(msg pnt.Mensagem) {
	cl, orig, id37 := msg.Texto(11), msg.Texto(41), msg.Texto(37)
	if msg.Texto(150) == "I" && m.consulta != nil && m.consulta.contaDoID[msg.Texto(584)] != "" {
		m.respostaDaConsulta(msg) // consulta do admin (v1.7 C): só leitura
		return
	}
	if msg.Texto(150) == "I" && m.conciliando && m.massReqIDs[msg.Texto(584)] {
		m.massUltima = m.agora()
		if ehNosso(cl) || ehNosso(orig) {
			c := msg
			m.massRespostas = append(m.massRespostas, &c)
		} else {
			m.massRespostas = append(m.massRespostas, nil) // ordem de outro (PT) na mesma conta
		}
		m.massChegadas = append(m.massChegadas, m.agora())
		m.respostaMass(msg.Texto(584), msg)
		return
	}
	if !ehNosso(cl) && !ehNosso(orig) && m.por37[id37] == nil {
		return // ordem do PT (ou de outro) na mesma conta
	}
	o := m.localizar(id37, cl, orig)
	if o == nil {
		m.registrarRecebida(nil, msg)
		m.al.Emitir("DESCONHECIDA", "", fmt.Sprintf("ER de ordem KM sem registro: 11=%s 37=%s", cl, id37), 0)
		return
	}
	if !m.registrarRecebida(o, msg) {
		slog.Info("ExecID repetido, ignorado", "execid", msg.Texto(17), "clordid", o.ClOrdAtual)
		return
	}
	m.aplicarExecReport(m.donoDa[o], o, msg)
}

func (m *Motor) confirmar(op *operacao, o *ordem) {
	if o.Estado == dominio.Enviando || o.Estado == dominio.SemConfirmacao || o.Estado == dominio.Desconhecida {
		era := o.Estado
		o.Estado = dominio.Pendente
		if era == dominio.SemConfirmacao && !m.haSemConfirmacaoNa(op) {
			m.al.Resolver(chaveOp("SEM_CONFIRMACAO", op))
		}
	}
}

func (m *Motor) haSemConfirmacaoNa(op *operacao) bool {
	for _, o := range op.ordens {
		if o.Estado == dominio.SemConfirmacao {
			return true
		}
	}
	return false
}

func (m *Motor) aplicarExecReport(op *operacao, o *ordem, msg pnt.Mensagem) {
	et, st := msg.Texto(150), msg.Texto(39)
	if id := msg.Texto(37); id != "" && id != "NONE" && o.OrderID == "" {
		o.OrderID = id
		m.por37[id] = o
	}
	if s := msg.Texto(198); s != "" {
		o.SecID = s
	}
	m.observarDisparo(op, o, st, msg)
	if o.Papel == dominio.Protecao {
		switch {
		case et == "0" || et == "5":
			o.sinalDisparoEm = timeZero // aceita (ou com gatilho novo): conta de novo
		case et == "I" || st == "B" || et == "1" || et == "F":
			o.sinalDisparoEm = m.agora()
		}
	}
	estavaEncerrada := o.Estado.Final() && o.Estado != dominio.FalhaEnvio
	if et != "I" {
		m.confirmar(op, o)
	}
	m.observarErro(o, st, msg)
	if o.Papel == dominio.Protecao && o.emErroDesde.IsZero() {
		m.al.Resolver(chaveOp("PROTECAO_EM_ERRO_PRESA", op)) // a 1014 saiu do erro
	}

	cum, temCum := msg.Inteiro(14)
	last, temLast := msg.Inteiro(32)
	if !temCum && et == "F" && temLast {
		cum, temCum = o.QtdExec+last, true
	}
	if temCum && cum > o.QtdExec {
		avg, _ := msg.Decimal(6)
		lastPx, _ := msg.Decimal(31)
		m.aplicarFill(op, o, cum, avg, last, lastPx, estavaEncerrada)
	}

	m.medirOrdem(o, et)
	switch et {
	case "A":
		if o.Estado == dominio.Pendente || o.Estado == dominio.Enviando {
			o.Estado = dominio.Pendente
			if o.pendenteDesde.IsZero() {
				o.pendenteDesde = m.agora()
			}
		}
	case "0":
		if !o.Estado.Final() {
			o.Estado = ativaOuParcial(o)
		}
		if o.Papel == dominio.Protecao && !op.Estado.Final() && op.saidaRep == nil {
			m.protecaoAceita(op, o)
		}
	case "5":
		q38, _ := msg.Inteiro(38)
		m.replaceConfirmado(op, o, msg.Texto(11), q38)
	case "6":
		// cancel pendente: o PnT recebeu o pedido; o 39=4 vem depois (na HML, ~5 s, v1.3 F2)
		if o.pend == pendCancel && o.cancelPendenteEm.IsZero() {
			o.cancelPendenteEm = m.agora()
		}
	case "D":
		// Restated (ex.: reativação depois do estado de erro, F14): só atualiza o estado, sem efeito
		if !o.Estado.Final() && (st == "0" || st == "1") {
			o.Estado = ativaOuParcial(o)
		}
	case "4":
		limparPendencia(o)
		o.Estado = dominio.Cancelada
		motivo := "CANCELADA"
		if t := strings.TrimSpace(msg.Texto(58)); o.Papel == dominio.Entrada && reRecusaCorretora.MatchString(t) {
			// v1.36.2 §3.1: a corretora recusou por dentro do robô (17/11, margem de day trade). O
			// texto decide, mesmo com o cancel do prazo nosso pendente (P1)
			o.MotivoRejeicao = cortarTexto(t, maxMotivoRejeicao)
			op.textoEncerramento, motivo = o.MotivoRejeicao, motivoRejeitadaCorretora
		}
		if !estavaEncerrada {
			m.ordemEncerrada(op, o, motivo)
		}
	case "C":
		limparPendencia(o)
		o.Estado = dominio.Expirada
		if !estavaEncerrada {
			m.ordemEncerrada(op, o, "EXPIRADA")
		}
	case "8":
		texto, cod := msg.Texto(58), msg.Texto(103)
		limparPendencia(o)
		o.Estado = dominio.Rejeitada
		o.MotivoRejeicao = strings.TrimSpace("[" + cod + "] " + texto)
		if !estavaEncerrada {
			m.ordemRejeitada(op, o, texto, cod)
		}
	case "I":
		m.statusDaOrdem(op, o, st, estavaEncerrada)
	default:
		if (o.Estado == dominio.Pendente) && (st == "0" || st == "1") {
			o.Estado = ativaOuParcial(o)
		}
	}
	if st == "2" && o.QtdExec < o.Qtd {
		// ex.: mass status de HML 2025 com 39=2 e 14=0: sem CumQty não há como saber a posição
		m.marcarDivergente(op, fmt.Sprintf("39=2 sem CumQty correspondente (%d/%d) em %s", o.QtdExec, o.Qtd, o.ClOrdAtual))
	} else if st == "2" && o.Estado != dominio.Executada && !estavaEncerrada {
		limparPendencia(o)
		o.Estado = dominio.Executada
		m.ordemEncerrada(op, o, "EXECUTADA")
	} else if st == "1" && (o.Estado == dominio.Ativa || o.Estado == dominio.Pendente) {
		o.Estado = dominio.Parcial
	}
	m.salvarOrdem(o)
	m.salvarOp(op)
}

// nomePapel: o rótulo das métricas por ordem.
func nomePapel(p dominio.Papel) string {
	switch p {
	case dominio.Entrada:
		return "ENTRADA"
	case dominio.Protecao:
		return "PROTECAO"
	}
	return "SAIDA"
}

// medirOrdem (v1.9 M): envio → 39=A, 39=A → 39=0, envio → 39=0, só das ordens enviadas neste
// processo e só a primeira vez de cada.
func (m *Motor) medirOrdem(o *ordem, et string) {
	if o.envioReal.IsZero() {
		return
	}
	agora := time.Now()
	switch {
	case et == "A" && !o.mediuA:
		o.mediuA, o.aReal = true, agora
		metricas.EnvioAte39A.Observar(agora.Sub(o.envioReal).Seconds(), nomePapel(o.Papel))
	case et == "0" && !o.mediuAceite:
		o.mediuAceite = true
		metricas.EnvioAteAceite.Observar(agora.Sub(o.envioReal).Seconds(), nomePapel(o.Papel))
		if !o.aReal.IsZero() {
			metricas.De39AAte390.Observar(agora.Sub(o.aReal).Seconds(), nomePapel(o.Papel))
		}
	}
}

// observarDisparo (v1.3 J2): a 1014 dispara dentro do PnT — 150=I 39=B com 20807 (quantidade
// enviada ao mercado) > 0 e 20806 (preço enviado), texto [DSA-122] (HML 14/10, roteiro 05). O 39=B
// não é terminal: quem encerra são os fills. O primeiro vira o evento PROTECAO_DISPARADA e arma o
// gatilho explícito do stop furado (verificarFuro). Os 39=B seguintes, e os de 20807=0 ("Delaying
// final state 'Finished'", depois do fill), não mudam nada.
func (m *Motor) observarDisparo(op *operacao, o *ordem, st string, msg pnt.Mensagem) {
	if o.Papel != dominio.Protecao || st != "B" || !o.disparadaEm.IsZero() {
		return
	}
	q, ok := msg.Inteiro(20807)
	if (!ok || q <= 0) && op.saidaRep == nil {
		// v1.12: na saída por replace, qualquer 39=B é o disparo (HML 19/10, op 900000027: o disparo
		// do gatilho ultrapassado veio só com "Delaying final state", 20807=0)
		return
	}
	o.disparadaEm, o.qtdNoDisparo = m.agora(), o.QtdExec
	px, _ := msg.Decimal(20806)
	slog.Info("1014 disparada no PnT", "op", op.OperacaoID, "clordid", o.ClOrdAtual, "qtd_enviada", q, "preco_enviado", px, "58", msg.Texto(58))
	if op.saidaRep != nil {
		return // v1.11: o disparo é a saída por replace, não o stop (o Kalman não vê PROTECAO_DISPARADA)
	}
	m.publicar("PROTECAO_DISPARADA", op, map[string]any{"qtd_enviada": q, "preco_enviado": px, "preco_stop": o.Stop, "preco_limite": o.StopLim, "stop_origem": op.stopOrigem()})
}

// observarErro (v1.1 F14): 39=7 é o estado de erro do PnT. Com 20856=Y a ordem volta sozinha
// (150=D/39=0) em milissegundos — no log real de HML, 0 a 16 ms. O motor só registra; age se
// não voltar em ESPERA_ERRO_S (tratarErros, tick.go). Qualquer outro 39 encerra o estado de erro.
func (m *Motor) observarErro(o *ordem, st string, msg pnt.Mensagem) {
	if st == "7" {
		if o.emErroDesde.IsZero() {
			o.emErroDesde = m.agora()
			o.erroTexto = strings.TrimSpace(msg.Texto(58))
			o.erroTratado = false
			slog.Warn("ordem em estado de erro no PnT (39=7)", "clordid", o.ClOrdAtual, "texto", o.erroTexto)
		}
		return
	}
	if !o.emErroDesde.IsZero() && st != "" {
		slog.Info("ordem saiu do estado de erro", "clordid", o.ClOrdAtual, "39", st, "150", msg.Texto(150), "depois_de", m.agora().Sub(o.emErroDesde))
		o.emErroDesde, o.erroTratado = timeZero, false
	}
}

func ativaOuParcial(o *ordem) dominio.EstadoOrdem {
	if o.QtdExec > 0 {
		return dominio.Parcial
	}
	return dominio.Ativa
}

// statusDaOrdem: 150=I (mass status) — concilia o estado.
func (m *Motor) statusDaOrdem(op *operacao, o *ordem, st string, estavaEncerrada bool) {
	viva := st == "0" || st == "1" || st == "A" || st == "E" || st == "6" || st == "7"
	final := st == "4" || st == "8" || st == "C"
	switch {
	case viva && estavaEncerrada:
		m.al.Emitir("CONCILIACAO", "", fmt.Sprintf("ordem viva na %s e encerrada na tabela, atualizando: %s", op.corretora(), o.ClOrdAtual), op.OperacaoID)
		o.Estado = ativaOuParcial(o)
	case viva:
		if o.Estado == dominio.Enviando || o.Estado == dominio.SemConfirmacao || o.Estado == dominio.Desconhecida || o.Estado == dominio.Pendente {
			m.confirmar(op, o)
			if st == "A" {
				o.Estado = dominio.Pendente
			} else {
				o.Estado = ativaOuParcial(o)
			}
			if o.Papel == dominio.Protecao && st != "A" && !op.Estado.Final() {
				m.protecaoAceita(op, o)
			}
		}
	case final && !estavaEncerrada:
		m.confirmar(op, o)
		m.al.Emitir("CONCILIACAO", "", fmt.Sprintf("ordem encerrada na %s (39=%s) e viva na tabela: %s", op.corretora(), st, o.ClOrdAtual), op.OperacaoID)
		limparPendencia(o)
		motivo := map[string]string{"4": "CANCELADA", "8": "REJEITADA", "C": "EXPIRADA"}[st]
		o.Estado = map[string]dominio.EstadoOrdem{"4": dominio.Cancelada, "8": dominio.Rejeitada, "C": dominio.Expirada}[st]
		m.ordemEncerrada(op, o, motivo)
	case st == "2":
		m.confirmar(op, o)
	}
}

// aplicarFill: posição pelo maior CumQty de cada ordem (F7). Fill repetido não muda nada.
func (m *Motor) aplicarFill(op *operacao, o *ordem, cum int, avg decimal.Decimal, lastQty int, lastPx decimal.Decimal, estavaEncerrada bool) {
	if m.agregado.valido {
		m.somarContribuicao(op, -1) // sai a parte de antes do fill; volta a de depois (abaixo)
	}
	antes := o.QtdExec
	delta := cum - antes
	var px decimal.Decimal
	switch {
	case lastQty == delta && lastPx.IsPositive():
		px = lastPx
	case avg.IsPositive() && antes > 0 && o.PrecoMedio.IsPositive():
		px = avg.Mul(decimal.NewFromInt(int64(cum))).Sub(o.PrecoMedio.Mul(decimal.NewFromInt(int64(antes)))).Div(decimal.NewFromInt(int64(delta))).Round(4)
	case avg.IsPositive():
		px = avg
	default:
		px = lastPx
	}
	if avg.IsPositive() {
		o.PrecoMedio = avg
	} else if px.IsPositive() {
		o.PrecoMedio = o.PrecoMedio.Mul(decimal.NewFromInt(int64(antes))).Add(px.Mul(decimal.NewFromInt(int64(delta)))).Div(decimal.NewFromInt(int64(cum))).Round(4)
	}
	if !o.envioReal.IsZero() && !o.mediuFill {
		o.mediuFill = true
		metricas.EnvioAteFill.Observar(time.Since(o.envioReal).Seconds(), nomePapel(o.Papel))
	}
	o.QtdExec = cum
	if o.Papel == dominio.Protecao && !o.disparadaEm.IsZero() && cum < o.Qtd {
		// v1.36.5 (D1, roteiro 143c): o fill parcial da 1014 disparada recomeça o relógio do "disparou e
		// nenhum fill chegou": sem fill novo em ESPERA_STOP_S, o resto é cancelado e sai pela 1031 só da
		// quantidade que falta. F4 (E2, roteiro 151): também fora da saída por replace (verificarFuro), a
		// stop do servidor que executou parte e parou
		o.disparadaEm, o.qtdNoDisparo = m.agora(), cum
	}
	if m.agregado.valido {
		m.somarContribuicao(op, 1)
	}
	slog.Info("FILL", "clordid", o.ClOrdAtual, "orderid", o.OrderID, "delta", delta, "preco", px, "cum", cum)
	if !px.IsPositive() {
		m.al.Emitir(m.codigoRecusa(op), "", fmt.Sprintf("fill sem preço em %s", o.ClOrdAtual), op.OperacaoID)
	}
	if cum > o.Qtd {
		m.marcarDivergente(op, fmt.Sprintf("execução acima da quantidade da ordem %s (%d/%d)", o.ClOrdAtual, cum, o.Qtd))
	}

	if o.Papel == dominio.Entrada {
		m.fillEntrada(op, o, delta, px, estavaEncerrada)
		return
	}

	origem := op.OrigemSaida
	if o.Papel == dominio.Protecao && op.saidaRep != nil && !op.saidaRep.aceitoEm.IsZero() {
		// v1.11: a 1014 com o gatilho além do preço é a saída pedida: origem e motivo do pedido
	} else if o.Papel == dominio.Protecao {
		origem = "STOP_SERVIDOR"
		op.OrigemSaida = "STOP_SERVIDOR"
		if op.MotivoSaida == "" {
			op.MotivoSaida = "STOP_SERVIDOR"
		}
		if op.SaidaPedidaEm.IsZero() {
			op.SaidaPedidaEm = m.agora()
		}
	}
	if origem == "" {
		origem = "GESTOR"
	}
	if estavaEncerrada {
		m.al.Emitir("FILL_ORDEM_ENCERRADA", "", fmt.Sprintf("fill em ordem já encerrada, aceito: %s +%d", o.ClOrdAtual, delta), op.OperacaoID)
	}
	d := map[string]any{"qtd": delta, "preco": px, "origem": origem}
	if origem == "STOP_SERVIDOR" {
		d["stop_origem"] = op.stopOrigem() // v1.19
	}
	m.publicar("SAIDA_EXECUTADA", op, d)
	pos := op.posicao()
	switch {
	case pos == 0:
		m.zerada(op)
	case pos*int(op.Lado) < 0:
		m.marcarDivergente(op, fmt.Sprintf("posição invertida (%d) na operação %d", pos, op.OperacaoID))
		for _, x := range op.ordens {
			if x.Papel != dominio.Entrada && x.viva() {
				m.cancelar(x)
			}
		}
		m.mudar(op, dominio.Saindo)
		op.proximaSaidaEm = m.agora().Add(m.p.RetentativaProtecao)
	}
}

func (m *Motor) fillEntrada(op *operacao, o *ordem, delta int, px decimal.Decimal, estavaEncerrada bool) {
	qe := op.qtdEntrada()
	pm, _ := op.medio(true)
	if op.EncerrouEntrada {
		// A3: fill depois da espera de encerramento → ENTRADA_TARDIA: protege e zera; o gestor só registra
		m.al.Emitir("ENTRADA_TARDIA", "", fmt.Sprintf("fill de entrada depois do encerramento: %s +%d; protegendo e zerando", o.ClOrdAtual, delta), op.OperacaoID)
		m.publicar("ENTRADA_EXECUTADA", op, map[string]any{"qtd": delta, "preco": px, "qtd_total": qe, "preco_medio": pm, "tardio": true})
		if op.Estado.Final() {
			op.Estado = dominio.PosicionadaSemProtecao
			op.SaidaPedidaEm, op.OrigemSaida, op.MotivoSaida = timeZero, "", ""
			op.semProtecaoDesde = m.agora()
			op.zerarAposProtecao = true
			m.salvarOp(op)
		}
		m.ajustarProtecao(op)
		return
	}
	if estavaEncerrada {
		m.al.Emitir("FILL_ORDEM_ENCERRADA", "", fmt.Sprintf("fill em ordem já encerrada, aceito: %s +%d", o.ClOrdAtual, delta), op.OperacaoID)
	}
	m.publicar("ENTRADA_EXECUTADA", op, map[string]any{"qtd": delta, "preco": px, "qtd_total": qe, "preco_medio": pm, "tardio": false})
	if op.saidaAposEntrada {
		op.saidaAposEntrada = false
		m.prosseguirSaida(op)
		return
	}
	if op.Estado.Saindo() {
		return
	}
	if op.Estado == dominio.Entrando || op.Estado == dominio.EncerradaSemEntrada {
		m.mudar(op, dominio.PosicionadaSemProtecao)
		op.semProtecaoDesde = m.agora()
	}
	m.ajustarProtecao(op)
}

// qtdER: a 38 do 150=5 (0 = ausente). F4 (E3): na Flexscan, a stop aceita com outra qtd que a pedida
// (a corretora ignorou o qtty do PUT) fica com a qtd da corretora e é cancelada e recriada com a posição.
func (m *Motor) replaceConfirmado(op *operacao, o *ordem, clNovo string, qtdER int) {
	if clNovo != "" {
		o.ClOrdAtual = clNovo
		m.porClOrd[clNovo] = o
	}
	qtdAntes, stopAntes, limAntes := o.Qtd, o.Stop, o.StopLim
	origemPend := o.origemPend
	qtdDivergente := o.pend == pendReplace && o.Papel == dominio.Protecao && op.conector() == dominio.ConectorFlexscan &&
		qtdER > 0 && qtdER != o.qtdPend
	if qtdDivergente {
		m.al.Emitir("PROTECAO_QTD_DIVERGENTE", chaveOp("PROTECAO_QTD_DIVERGENTE", op),
			fmt.Sprintf("stop %s aceita pela %s com qtd %d, pedida %d (posição %d): cancelando e recriando, operação %d",
				o.ClOrdAtual, op.corretora(), qtdER, o.qtdPend, op.posicao(), op.OperacaoID), op.OperacaoID)
		o.qtdPend = qtdER
	}
	if o.pend == pendReplace {
		o.Qtd = o.qtdPend
		if o.precoPend != 0 {
			o.Preco = o.precoPend
		}
		if o.stopPend != 0 {
			o.Stop, o.StopLim = o.stopPend, o.stopLimPend
		}
	}
	cancelarDepois := o.cancelarApos
	o.cancelarApos = false
	limparPendencia(o)
	if qtdDivergente && !cancelarDepois && !op.saidaAposReplace && op.saidaRep == nil && !op.Estado.Saindo() && !op.Estado.Final() {
		// a stop com menos (ou mais) contratos que a posição não fica: o cancel e a recriação da P8
		// (ordemEncerrada → falhaProtecao), como a 1014 em erro
		o.canceladaPorErro, o.canceladaPorQtd = true, true
		m.salvarOrdem(o)
		m.cancelar(o)
		return
	}
	if o.Papel == dominio.Protecao && op.saidaRep != nil {
		// v1.11: o replace de saída (gatilho além do preço) não é ajuste nem proteção nova
		m.replaceDeSaidaConfirmado(op)
	} else if o.Papel == dominio.Protecao {
		op.rejeicoesProtecao = 0
		ajustada := op.StopAjustado != 0 && o.Stop != stopAntes
		if o.Stop != stopAntes {
			// v1.19: a origem vale quando a corretora confirma; sem a do pedido (restart), a do
			// gatilho ajustado se for ele; senão desconhecida (v1.20)
			switch {
			case origemPend != "":
				op.StopOrigem = origemPend
			case o.Stop == op.StopAjustado:
				op.StopOrigem = op.origemDoCalculo()
			default:
				op.StopOrigem = ""
			}
			o.origemStop = op.StopOrigem
		}
		if o.Qtd != qtdAntes || !ajustada {
			m.publicar("PROTEGIDA", op, map[string]any{"preco_stop": o.Stop, "preco_limite": o.StopLim, "qtd": o.Qtd, "stop_origem": op.stopOrigem()})
		}
		if ajustada {
			// ajuste do gestor confirmado (v1.4 K1)
			m.publicar("PROTECAO_AJUSTADA", op, map[string]any{"preco_stop": o.Stop, "preco_limite": o.StopLim, "qtd": o.Qtd,
				"preco_stop_anterior": stopAntes, "preco_limite_anterior": limAntes, "stop_origem": op.stopOrigem()})
		}
	}
	switch {
	case cancelarDepois:
		op.saidaAposReplace = false // um cancel pedido depois (stop furado...) vale mais
		m.cancelar(o)
	case o.Papel == dominio.Protecao && op.saidaAposReplace:
		m.decidirSaidaAposReplace(op, o, false) // v1.36.3 §4
	case o.Papel == dominio.Protecao && op.protecaoDesatualizada:
		m.ajustarProtecao(op)
	}
}

// eraAjuste: o pedido pendente da 1014 é um replace só de gatilho (ajuste do gestor, v1.4 K1).
func (m *Motor) eraAjuste(op *operacao, o *ordem) bool {
	return o.Papel == dominio.Protecao && o.pend == pendReplace && op.StopAjustado != 0 &&
		o.qtdPend == o.Qtd && o.stopPend != 0 && o.stopPend != o.Stop
}

// ordemEncerrada: executada, cancelada ou expirada.
func (m *Motor) ordemEncerrada(op *operacao, o *ordem, motivo string) {
	o.cancelarApos = false
	if op.encerrandoFora {
		m.terminarForaSePronto(op) // v1.28 §3: o cancel da stop da confirmação de posição 0
		return
	}
	if !op.SuspensaEm.IsZero() && o.Papel != dominio.Entrada {
		return // v1.28 §3: nada automático na operação suspensa (nem recriar a stop)
	}
	switch o.Papel {
	case dominio.Entrada:
		m.encerrarEntrada(op, motivo, motivo == "EXECUTADA")
	case dominio.Protecao:
		op.saidaAposReplace = false
		switch {
		case op.Estado == dominio.CancelandoProtecao:
			m.al.Resolver(chaveOp("CANCEL_SEM_RESPOSTA", op))
			m.mudar(op, dominio.Saindo)
			m.enviarSaida(op)
		case !op.Estado.Saindo() && !op.Estado.Final() && op.posicao() != 0:
			// 1014 encerrada sem pedido nosso (cancelada ou expirada pelo PnT): recria na hora, com o
			// limite de tentativas (v1.1 P8)
			causa := "1014 " + strings.ToLower(motivo) + " pela " + op.corretora() + " sem pedido nosso"
			if o.canceladaPorErro {
				// cancelada por nós porque ficou em erro (F14): proteção ausente, mesma regra
				causa = "1014 em estado de erro na " + op.corretora() + ", cancelada"
			}
			if o.canceladaPorQtd {
				causa = "stop com a qtd divergente na " + op.corretora() + ", cancelada"
			}
			slog.Warn("1014 encerrada com posição aberta: recriando", "op", op.OperacaoID, "motivo", causa, "clordid", o.ClOrdAtual)
			m.mudar(op, dominio.PosicionadaSemProtecao)
			op.semProtecaoDesde = m.agora()
			m.falhaProtecao(op, causa)
		}
	case dominio.Saida:
		m.al.Resolver(chaveOp("SAIDA_SEM_FILL", op))
		if op.Estado == dominio.Saindo && op.posicao() != 0 {
			op.proximaSaidaEm = m.agora()
		}
	}
}

func (m *Motor) ordemRejeitada(op *operacao, o *ordem, texto, codigo string) {
	m.publicar("RECUSADA", op, map[string]any{"papel": o.Papel.String(), "motivo": texto, "codigo": codigo, "clordid": o.ClOrdAtual})
	m.al.Emitir(m.codigoRecusa(op), "", fmt.Sprintf("recusa da %s %s: [%s] %s", op.corretora(), o.ClOrdAtual, codigo, texto), op.OperacaoID)
	switch o.Papel {
	case dominio.Entrada:
		op.textoEncerramento = o.MotivoRejeicao // v1.36.2 P2: "[103] 58" no ENTRADA_ENCERRADA
		m.encerrarEntrada(op, "REJEITADA", true)
	case dominio.Protecao:
		m.protecaoRejeitada(op, texto)
	case dominio.Saida:
		op.proximaSaidaEm = m.agora().Add(m.p.RetentativaProtecao)
	}
}

// encerrarEntrada: ENTRADA_ENCERRADA imediato (executada, rejeitada, desconhecida) ou depois de
// ESPERA_ENCERRAMENTO_S (cancelada, expirada) — A3.
func (m *Motor) encerrarEntrada(op *operacao, motivo string, imediato bool) {
	if op.viva(dominio.Entrada) != nil || op.EncerrouEntrada {
		return
	}
	if !imediato {
		if op.encerramentoEm.IsZero() {
			op.encerramentoEm = m.agora().Add(m.p.EsperaEncerramento)
			op.motivoEncerramento = motivo
		}
		return
	}
	op.EncerrouEntrada = true
	op.encerramentoEm = timeZero
	pm, _ := op.medio(true)
	m.publicar("ENTRADA_ENCERRADA", op, map[string]any{"qtd_final": op.qtdEntrada(), "preco_medio": pm, "motivo": motivo,
		"texto": nuloSeVazio(op.textoEncerramento)})
	switch {
	case op.qtdEntrada() == 0 && op.posicao() == 0:
		op.saidaAposEntrada = false
		if !op.Estado.Final() {
			m.mudar(op, dominio.EncerradaSemEntrada)
		}
	case op.saidaAposEntrada:
		op.saidaAposEntrada = false
		m.prosseguirSaida(op)
	}
	m.salvarOp(op)
}

func (m *Motor) cancelRejeitado(msg pnt.Mensagem) {
	o := m.localizar(msg.Texto(37), msg.Texto(11), msg.Texto(41))
	if o == nil {
		if ehNosso(msg.Texto(11)) || ehNosso(msg.Texto(41)) {
			m.registrarRecebida(nil, msg)
			m.al.Emitir(m.codigoRecusa(nil), "", "35=9 de ordem KM desconhecida: 11="+msg.Texto(11), 0)
		}
		return
	}
	m.registrarRecebida(o, msg)
	op := m.donoDa[o]
	era := o.pend
	if era == semPendencia && (op.Estado.Final() || op.Estado == dominio.AguardandoStop) {
		// v1.36.3 §3.2 (op 234820): o PnT repete o 35=9 do mesmo pedido, até 69 s depois do fill.
		// Sem pedido nosso pendente e com a stop executando ou a operação encerrada, só registro
		slog.Info("35=9 repetido ou atrasado: só registro", "op", op.OperacaoID, "clordid", msg.Texto(11),
			"estado", op.Estado, "texto", msg.Texto(58))
		return
	}
	ajuste, stopPedido := m.eraAjuste(op, o), o.stopPend
	cancelarDepois := o.cancelarApos
	o.cancelarApos = false
	limparPendencia(o)
	m.confirmar(op, o)
	texto := strings.TrimSpace("[" + msg.Texto(102) + "] " + msg.Texto(58))
	eraCancel := era == pendCancel || (era == semPendencia && msg.Texto(434) == "1")
	if eraCancel {
		switch {
		case o.Papel == dominio.Protecao && op.Estado == dominio.CancelandoProtecao:
			m.al.Resolver(chaveOp("CANCEL_SEM_RESPOSTA", op))
			switch {
			case op.furado && op.semDisparo && stopEmExecucao(o, msg, texto):
				// v1.36.4: a stop sem disparo disparou por fim (o cancel chegou tarde): a 1031 seria
				// uma segunda venda; espera os fills, como no cancel rejeitado da v1.36.3
				m.alertarRecusa(op, o, msg, "CANCEL_STOP_REJEITADO", fmt.Sprintf("cancel da 1014 sem disparo rejeitado (%s): a stop disparou por fim; aguardando fills do stop, operação %d", texto, op.OperacaoID))
				m.mudar(op, dominio.AguardandoStop)
				op.aguardandoStopDesde = m.agora()
			case op.furado && op.semDisparo:
				// v1.36.4: a 1014 sem disparo segue viva: nada de 1031 com ela viva (seriam duas vendas
				// se ela disparar depois); o tick (CANCELANDO_PROTECAO) repete o cancel
				m.alertarRecusa(op, o, msg, m.codigoRecusa(op), fmt.Sprintf("cancel da 1014 sem disparo rejeitado (%s): ela segue viva; o cancel é repetido, operação %d", texto, op.OperacaoID))
			case op.furado && msg.Texto(39) == "2":
				// v1.36.5 (D2, roteiro 146b): a recusa diz que a stop já executou (39=2; na Flexscan, o
				// 400 "Finalizado" com a consulta ainda sem o fill): a 1031 seria uma venda a mais;
				// espera o fill, como no cancel rejeitado sem furo
				m.alertarRecusa(op, o, msg, "CANCEL_STOP_REJEITADO", fmt.Sprintf("cancel da 1014 furada rejeitado (%s): a stop já executou; aguardando o fill do stop, operação %d", texto, op.OperacaoID))
				m.mudar(op, dominio.AguardandoStop)
				op.aguardandoStopDesde = m.agora()
				op.recusaExecutou = true
			case op.furado:
				m.mudar(op, dominio.Saindo)
				m.enviarSaida(op)
			default:
				// a 1014 provavelmente já disparou: não manda a saída, espera os fills
				m.alertarRecusa(op, o, msg, "CANCEL_STOP_REJEITADO", fmt.Sprintf("cancel da 1014 rejeitado (%s): aguardando fills do stop, operação %d", texto, op.OperacaoID))
				m.mudar(op, dominio.AguardandoStop)
				op.aguardandoStopDesde = m.agora()
				op.recusaExecutou = msg.Texto(39) == "2" // v1.36.5 (D2)
			}
		case o.Papel == dominio.Protecao && o.canceladaPorErro:
			m.cancelProtecaoEmErroRejeitado(op, o, msg, texto)
		case o.Papel == dominio.Entrada && jaTerminou(msg):
			// v1.36.2 §3.2 (17/11, a 234779): o nosso cancel da entrada chegou depois de ela terminar
			// na corretora; o relatório final vem a seguir. Sem ele em ESPERA_FILL_POS_RECUSA_S, o
			// alerta de antes e o mass status (P3)
			slog.Info("cancel da entrada recusado: a ordem já terminou na corretora; aguardando o relatório final",
				"op", op.OperacaoID, "clordid", o.ClOrdAtual, "39", msg.Texto(39), "texto", texto)
			o.cancelTerminalEm = m.agora()
			o.cancelTerminalTexto = fmt.Sprintf("cancel rejeitado (%s): %s", texto, o.ClOrdAtual)
		default:
			m.alertarRecusa(op, o, msg, m.codigoRecusa(op), fmt.Sprintf("cancel rejeitado (%s): %s", texto, o.ClOrdAtual))
		}
	} else {
		if o.Papel == dominio.Protecao && op.saidaRep != nil {
			if stopEmExecucao(o, msg, texto) {
				// v1.36.3 §3.3: a stop executa; não é recusa a investigar
				m.alertarRecusa(op, o, msg, "CANCEL_STOP_REJEITADO", fmt.Sprintf("replace de saída da 1014 rejeitado (%s): aguardando fills do stop, operação %d", texto, op.OperacaoID))
			} else {
				m.alertarRecusa(op, o, msg, m.codigoRecusa(op), fmt.Sprintf("replace de saída da 1014 rejeitado (%s): %s", texto, o.ClOrdAtual))
			}
			m.replaceDeSaidaRecusado(op, o, msg, texto)
			m.salvarOrdem(o)
			m.salvarOp(op)
			return
		}
		st := msg.Texto(39)
		if o.Papel == dominio.Saida && o.viva() && (st == "2" || st == "4" || st == "8") {
			// v1.3 I1: a ordem já está terminal no PnT (HML 14/10: [IS-72], o fill veio 100 ms
			// depois). Repreço suspenso; espera o fill ou o 39=4; sem eles, mass status.
			o.recusaTerminalEm, o.recusaTerminal39 = m.agora(), st
			m.alertarRecusa(op, o, msg, m.codigoRecusa(op), fmt.Sprintf("replace da saída rejeitado com a ordem terminal na %s (39=%s) (%s): %s; repreço suspenso, aguardando o fill ou o 39=4 por %s",
				op.corretora(), st, texto, o.ClOrdAtual, m.p.EsperaFillPosRecusa))
			m.salvarOrdem(o)
			m.salvarOp(op)
			return
		}
		saidaPendente := o.Papel == dominio.Protecao && op.saidaAposReplace
		disparada := saidaPendente && stopEmExecucao(o, msg, texto)
		if disparada {
			// v1.36.3 §4: a saída esperava este replace, e a stop já executa
			m.alertarRecusa(op, o, msg, "CANCEL_STOP_REJEITADO", fmt.Sprintf("replace da 1014 rejeitado (%s): a stop executa; aguardando fills do stop, operação %d", texto, op.OperacaoID))
		} else {
			m.alertarRecusa(op, o, msg, m.codigoRecusa(op), fmt.Sprintf("replace rejeitado (%s): %s", texto, o.ClOrdAtual))
		}
		switch {
		case ajuste:
			m.ajusteRecusado(op, o, stopPedido, texto)
		case o.Papel == dominio.Protecao && !saidaPendente:
			m.protecaoRejeitada(op, texto)
		}
		switch {
		case cancelarDepois:
			op.saidaAposReplace = false
			m.cancelar(o)
		case saidaPendente:
			m.decidirSaidaAposReplace(op, o, disparada)
		}
	}
	m.salvarOrdem(o)
	m.salvarOp(op)
}

// cancelProtecaoEmErroRejeitado (v1.1 F17): o cancel da 1014 em erro voltou 35=9.
// "Não encontrada" (37=NONE ou "Robot Order not found") → a 1014 não existe mais: recria sob o
// limite da P8. Outro motivo → mass status agora e o estado real decide (conciliar).
func (m *Motor) cancelProtecaoEmErroRejeitado(op *operacao, o *ordem, msg pnt.Mensagem, texto string) {
	if msg.Texto(37) == "NONE" || strings.Contains(msg.Texto(58), "Robot Order not found") {
		o.Estado = dominio.Desconhecida
		m.salvarOrdem(o)
		m.recriarProtecaoAusente(op, "1014 em erro: cancel rejeitado, ordem não encontrada na "+op.corretora()+" "+texto)
		return
	}
	m.al.Emitir(m.codigoRecusa(op), "", fmt.Sprintf("cancel da 1014 em erro rejeitado %s: %s; mass status para decidir", texto, o.ClOrdAtual), op.OperacaoID)
	o.decidirNoMass = true
	if !m.conciliando && m.algumLogado() {
		m.conciliando = true
		m.massTentativas = 0
		m.pedirMassStatus()
	}
}

// recriarProtecaoAusente: a 1014 não existe mais no PnT → recria (mesmo gatilho e limite) sob o
// limite de tentativas da P8.
func (m *Motor) recriarProtecaoAusente(op *operacao, causa string) {
	if op.Estado.Saindo() || op.Estado.Final() || op.posicao() == 0 {
		return
	}
	slog.Warn("1014 ausente na corretora com posição aberta: recriando", "corretora", op.corretora(), "op", op.OperacaoID, "motivo", causa)
	m.mudar(op, dominio.PosicionadaSemProtecao)
	op.semProtecaoDesde = m.agora()
	m.falhaProtecao(op, causa)
}

// decidirProtecaoEmErro (F17), depois do mass status: terminal já foi recriada (ordemEncerrada,
// P8); ainda viva em 39=7 → não recria (pode reativar sozinha pelo 20856) e não zera: alerta
// crítico repetido + BLOQUEAR, decisão humana; reativada → a proteção voltou.
func (m *Motor) decidirProtecaoEmErro(op *operacao, o *ordem) {
	switch {
	case !o.viva():
	case !o.emErroDesde.IsZero():
		texto := ""
		if o.erroTexto != "" {
			texto = " (" + o.erroTexto + ")"
		}
		m.al.Emitir("PROTECAO_EM_ERRO_PRESA", chaveOp("PROTECAO_EM_ERRO_PRESA", op),
			fmt.Sprintf("1014 %s continua em estado de erro na %s%s e o cancel foi rejeitado: não recriada (pode reativar sozinha), posição %d mantida; entradas bloqueadas, decisão humana, operação %d", o.ClOrdAtual, op.corretora(), texto, op.posicao(), op.OperacaoID), op.OperacaoID)
		m.ativarParada("BLOQUEAR", "auto", fmt.Sprintf("1014 em erro sem cancel possível, operação %d", op.OperacaoID))
	default:
		m.al.Resolver(chaveOp("PROTECAO_EM_ERRO", op))
	}
}

// semOrdens: 35=j 380=101 "No orders found." — a resposta do PnT ao mass status de uma conta sem
// ordens (HML 14/10), sem a 372 (v1.3 E2).
const semOrdens = "101"

func (m *Motor) businessReject(msg pnt.Mensagem) {
	ref, refID, razao := msg.Texto(372), msg.Texto(379), msg.Texto(380)
	if c := m.consulta; c != nil && c.contaDoID[refID] != "" {
		// 35=j ao AF da consulta do admin (380=101: conta sem ordens): a conta respondeu
		m.registrarRecebida(nil, msg)
		c.feitas[c.contaDoID[refID]] = true
		m.fecharConsultaSePronta(false)
		return
	}
	if razao == semOrdens && (ref == "" || ref == "AF") {
		m.registrarRecebida(nil, msg)
		if m.conciliando {
			m.massUltima = m.agora()
			if st := m.massEstado[refID]; st != nil {
				st.feita = true // a conta respondeu: sem ordens (v1.10 C6)
				defer m.fecharMassSeCompleto()
			}
		}
		slog.Info("mass status: nenhuma ordem na conta (35=j 380=101)", "379", refID, "58", msg.Texto(58), "conciliando", m.conciliando)
		return
	}
	if ref == "AF" || m.massReqIDs[refID] {
		m.registrarRecebida(nil, msg)
		if razao == "4" {
			esperas := []time.Duration{1, 2, 5, 10, 10, 30}
			i := m.massTentativas
			if i >= len(esperas) {
				i = len(esperas) - 1
			}
			m.massProxima = m.agora().Add(esperas[i] * time.Second)
			m.massTentativas++
			slog.Info("mass status: sistema subindo (380=4)", "nova_tentativa_em", esperas[i]*time.Second)
			return
		}
		m.conciliando = false
		m.al.Emitir("MASS_STATUS_REJEITADO", "MASS_STATUS_REJEITADO", fmt.Sprintf("mass status rejeitado (380=%s): %s", razao, msg.Texto(58)), 0)
		m.ativarParada("BLOQUEAR", "auto", "mass status rejeitado")
		return
	}
	m.rejeicaoGenerica(msg, refID, fmt.Sprintf("35=j [380=%s] %s", razao, msg.Texto(58)))
}

// rejeicaoSessao: 35=3 do PnT, ligado à ordem pelo 45.
func (m *Motor) rejeicaoSessao(msg pnt.Mensagem) {
	m.observarTunel(msg)
	m.rejeicaoGenerica(msg, "", fmt.Sprintf("35=3 [373=%s tag %s] %s", msg.Texto(373), msg.Texto(371), msg.Texto(58)))
}

func (m *Motor) rejeicaoGenerica(msg pnt.Mensagem, refID, texto string) {
	cl := refID
	if cl == "" {
		if sq, ok := msg.Inteiro(45); ok {
			cl = m.clordPorSeq[sq]
		}
	}
	o := m.porClOrd[cl]
	m.registrarRecebida(o, msg)
	if o == nil {
		m.al.Emitir(m.codigoRecusa(nil), "", "rejeição sem ordem identificada: "+texto, 0)
		return
	}
	op := m.donoDa[o]
	m.confirmar(op, o)
	if o.pend != semPendencia && cl == o.clPend {
		eraCancel := o.pend == pendCancel
		ajuste, stopPedido := m.eraAjuste(op, o), o.stopPend
		limparPendencia(o)
		m.al.Emitir(m.codigoRecusa(op), "", "pedido rejeitado "+texto+": "+o.ClOrdAtual, op.OperacaoID)
		switch {
		case ajuste:
			m.ajusteRecusado(op, o, stopPedido, texto)
		case o.Papel == dominio.Protecao && !eraCancel:
			m.protecaoRejeitada(op, texto)
		}
	} else if o.viva() {
		o.Estado = dominio.Rejeitada
		o.MotivoRejeicao = texto
		m.ordemRejeitada(op, o, texto, "")
	}
	m.salvarOrdem(o)
	m.salvarOp(op)
}

// rejeicaoEnviada: a nossa biblioteca mandou 35=3 — a mensagem do PnT foi descartada (F9).
func (m *Motor) rejeicaoEnviada(msg pnt.Mensagem) {
	m.v.eventos = append(m.v.eventos, repo.EventoFIX{Direcao: "ENV", MsgType: "3", Texto: msg.Texto(58), Codigo: msg.Texto(373), Bruta: msg.Bruta, Em: m.agora()})
	m.al.Emitir("SESSAO_REJEITOU_MENSAGEM", "SESSAO_REJEITOU_MENSAGEM",
		fmt.Sprintf("a sessão rejeitou (35=3) a mensagem %s do PnT: %s", msg.Texto(45), msg.Texto(58)), 0)
	if !m.conciliando && m.algumLogado() {
		m.conciliando = true
		m.massTentativas = 0
		m.pedirMassStatus()
	}
}

// logonRecusado: o PnT recusou o logon por ainda segurar a sessão anterior (v1.3 D1). Depois de
// SESSAO_PRESA_ALERTA_S recusando, alerta crítico (tick); resolve no logon. A camada PnT já
// tenta de novo com espera crescente; a 1014 continua protegendo a posição no PnT.
func (m *Motor) logonRecusado(texto string) {
	m.v.eventos = append(m.v.eventos, repo.EventoFIX{Direcao: "REC", MsgType: "5", Texto: cortarTexto(texto, 1000), Bruta: texto, Em: m.agora()})
	m.registrarSessao("LOGON_RECUSADO", texto, origemPnT)
	if m.presaDesde.IsZero() {
		m.presaDesde = m.agora()
	}
	m.presaTexto = texto
	slog.Warn("logon recusado pelo PnT: a sessão anterior ainda está aberta lá", "texto", texto, "desde", m.presaDesde)
}

// storeIlegivel: o reenvio pedido pelo PnT não conseguiu ler o store FIX (v1.3 B1). A camada PnT
// derruba a sessão, repara o store e reconecta com espera crescente; resolve no logon seguinte.
func (m *Motor) storeIlegivel(texto string) {
	m.v.eventos = append(m.v.eventos, repo.EventoFIX{Direcao: "ENV", MsgType: "?", Texto: cortarTexto(texto, 1000), Bruta: texto, Em: m.agora()})
	m.al.Emitir("FIX_STORE_ILEGIVEL", "FIX_STORE_ILEGIVEL", "o reenvio pedido pelo PnT não conseguiu ler o store FIX; sessão derrubada, store reparado, reconexão com espera: "+cortarTexto(texto, 300), 0)
}

// mensagemIlegivel: a biblioteca descartou bytes do PnT que não conseguiu ler (F11). Pode ter sido
// um fill: alerta crítico e mass status na hora, sem esperar o heartbeat revelar o buraco.
func (m *Motor) mensagemIlegivel(texto string) {
	m.v.eventos = append(m.v.eventos, repo.EventoFIX{Direcao: "REC", MsgType: "?", Texto: cortarTexto(texto, 1000), Bruta: texto, Em: m.agora()})
	m.al.Emitir("MENSAGEM_ILEGIVEL", "MENSAGEM_ILEGIVEL", "a sessão descartou uma mensagem ilegível do PnT: "+cortarTexto(texto, 300), 0)
	if !m.conciliando && m.algumLogado() {
		m.conciliando = true
		m.massTentativas = 0
		m.pedirMassStatus()
	}
}

func cortarTexto(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (m *Motor) marcarDivergente(op *operacao, motivo string) {
	op.Divergente = true
	m.divergente = true
	m.al.Emitir("DIVERGENTE", "DIVERGENTE", "DIVERGENTE: "+motivo, op.OperacaoID)
	if m.parada == nil {
		m.ativarParada("BLOQUEAR", "auto", "divergência: "+motivo)
	}
}

// codigoRecusa (v1.19): RECUSA_PNT ou RECUSA_FLEXSCAN, pelo conector da operação; sem operação, pelo
// de onde veio a mensagem.
func (m *Motor) codigoRecusa(op *operacao) string {
	con := m.conectorMsg
	if op != nil {
		con = op.conector()
	}
	if con == dominio.ConectorFlexscan {
		return "RECUSA_FLEXSCAN"
	}
	return "RECUSA_PNT"
}

// alertarRecusa (v1.19): o 35=9 com 39=2 diz que a ordem já executou na corretora. Com o fill já
// aplicado, só registro; sem ele, o alerta espera ESPERA_FILL_POS_RECUSA_S e só sai se o fill não
// vier (verificarRecusasExecutadas). Outro 39: alerta na hora, como antes.
func (m *Motor) alertarRecusa(op *operacao, o *ordem, msg pnt.Mensagem, codigo, texto string) {
	if msg.Texto(39) != "2" {
		m.al.Emitir(codigo, "", texto, op.OperacaoID)
		return
	}
	if o.Estado == dominio.Executada {
		slog.Info("recusa com a ordem já executada e o fill aplicado: só registro", "op", op.OperacaoID, "clordid", o.ClOrdAtual, "texto", texto)
		return
	}
	slog.Info("recusa com a ordem já executada: aguardando o fill", "op", op.OperacaoID, "clordid", o.ClOrdAtual, "espera", m.p.EsperaFillPosRecusa, "texto", texto)
	o.recusaExecEm, o.recusaExecCodigo, o.recusaExecTexto = m.agora(), codigo, texto
}

// verificarRecusasExecutadas (v1.19): o fill da ordem que a corretora disse executada chegou? Sem ele
// em ESPERA_FILL_POS_RECUSA_S, o alerta adiado sai.
func (m *Motor) verificarRecusasExecutadas(op *operacao, agora time.Time) {
	for _, o := range op.ordens {
		switch {
		case o.recusaExecEm.IsZero():
		case o.Estado == dominio.Executada:
			o.recusaExecEm = timeZero
		case agora.Sub(o.recusaExecEm) >= m.p.EsperaFillPosRecusa:
			o.recusaExecEm = timeZero
			m.al.Emitir(o.recusaExecCodigo, "", fmt.Sprintf("%s; sem fill em %s", o.recusaExecTexto, m.p.EsperaFillPosRecusa), op.OperacaoID)
		}
	}
}

// v1.36.2 §3.1: a recusa da corretora por dentro do robô DSA (17/11, margem de day trade no
// BTGDAYTRADE). O PnT cancela a estratégia (39=4), sem 39=8 nem 103.
var reRecusaCorretora = regexp.MustCompile(`(?i)changed to Error state.*is Rejected`)

const (
	motivoRejeitadaCorretora = "REJEITADA_CORRETORA"
	maxMotivoRejeicao        = 500 // a coluna motivo_rejeicao
)

// jaTerminou: o 35=9 diz que a ordem já está terminal na corretora (39 = 2, 4, 8 ou C) ou que o
// cancel chegou tarde (102=1).
func jaTerminou(msg pnt.Mensagem) bool {
	switch msg.Texto(39) {
	case "2", "4", "8", "C":
		return true
	}
	return msg.Texto(102) == "1"
}

// verificarCancelTerminal (v1.36.2 P3): o relatório final da entrada cujo cancel foi recusado por
// já ter terminado chegou? Sem ele em ESPERA_FILL_POS_RECUSA_S, o RECUSA_PNT de antes e o mass status.
func (m *Motor) verificarCancelTerminal(op *operacao, agora time.Time) {
	for _, o := range op.ordens {
		switch {
		case o.cancelTerminalEm.IsZero():
		case o.Estado.Final():
			o.cancelTerminalEm = timeZero
		case agora.Sub(o.cancelTerminalEm) >= m.p.EsperaFillPosRecusa:
			o.cancelTerminalEm = timeZero
			m.al.Emitir(m.codigoRecusa(op), "", fmt.Sprintf("%s; sem o relatorio final em %s: mass status", o.cancelTerminalTexto, m.p.EsperaFillPosRecusa), op.OperacaoID)
			if !m.conciliando && m.algumLogado() {
				m.conciliando = true
				m.massTentativas = 0
				m.pedirMassStatus()
			}
		}
	}
}

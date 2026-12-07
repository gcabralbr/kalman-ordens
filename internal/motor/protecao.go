package motor

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/shopspring/decimal"

	"gammaquant.com.br/kalman-ordens/internal/dominio"
	"gammaquant.com.br/kalman-ordens/internal/metricas"
	"gammaquant.com.br/kalman-ordens/pnt"
)

// ajustarProtecao cria a 1014 ou faz o replace para a posição atual (Parte 3.4).
func (m *Motor) ajustarProtecao(op *operacao) {
	if op.Estado.Saindo() || op.Estado.Final() || op.saidaAposEntrada || !op.SuspensaEm.IsZero() {
		return
	}
	pos := op.posicao()
	if pos == 0 {
		return
	}
	agora := m.agora()
	if !op.retentativaProtEm.IsZero() && agora.Before(op.retentativaProtEm) {
		return
	}
	op.retentativaProtEm = timeZero
	lado := dominio.ParaZerar(pos)
	qtd := abs(pos)
	// comprado: stop de venda abaixo; gatilho arredonda para cima (mais perto), limite para baixo
	stop, lim := m.calcularStop(op, lado)
	p := op.viva(dominio.Protecao)
	if p == nil {
		if op.semProtecaoDesde.IsZero() {
			op.semProtecaoDesde = agora
		}
		o := m.novaOrdem(op, dominio.Protecao, lado, qtd, pnt.EstrategiaStop)
		o.Stop, o.StopLim, o.Preco = stop, lim, lim
		o.origemStop = op.origemDoCalculo()
		m.salvarOrdem(o)
		m.indexar(op, o)
		chegada := m.chegadaFIX
		m.enviarNova(op, o, func() {
			o.Estado = dominio.FalhaEnvio
			m.salvarOrdem(o)
			op.retentativaProtEm = m.agora().Add(m.p.RetentativaProtecao)
		}, func() {
			if !chegada.IsZero() {
				// a 1014 nova saiu por causa de uma mensagem do PnT (o fill da entrada): quanto esperou
				metricas.FillAteProtecao.Observar(time.Since(chegada).Seconds())
			}
		})
		slog.Info("PROTEÇÃO decidida", "clordid", o.ClOrdAtual, "stop", stop, "limite", lim, "qtd", qtd)
		return
	}
	if !p.disparadaEm.IsZero() {
		// disparada no PnT (v1.3 J2): a ordem filha está no mercado; quem decide são os fills
		op.protecaoDesatualizada = false
		return
	}
	if protecaoOcupada(p) {
		// um pedido por vez: manda só o estado final quando o atual responder
		op.protecaoDesatualizada = true
		return
	}
	op.protecaoDesatualizada = false
	// F4: a 38 do replace é a quantidade total da ordem (a já executada mais a que falta). Com a 1014
	// executada em parte, o que ela ainda protege é a posição: total = executado + posição (o ajuste
	// do stop numa 1014 de 3 com 1 executado vai com 3, não com 2)
	qtd += p.QtdExec
	if p.Qtd == qtd && p.Lado == lado && op.StopAjustado != 0 && abs64(stop-p.Stop) < m.p.AjusteDegrauMin {
		return // ajuste menor que o degrau mínimo em relação ao que está no PnT (v1.4 K1)
	}
	if p.Qtd != qtd || p.Stop != stop || p.Lado != lado {
		m.replace(p, qtd, lim, stop, lim)
		p.origemPend = op.origemDoCalculo()
	}
}

func (m *Motor) protecaoAceita(op *operacao, p *ordem) {
	op.semProtecaoDesde = timeZero
	if p.origemStop != "" {
		// a 1014 enviada por este processo; a de antes do restart (sem origem em memória) mantém a
		// gravada, e sem gravada fica desconhecida (v1.20)
		op.StopOrigem = p.origemStop
	}
	m.al.Resolver(chaveOp("SEM_PROTECAO", op))
	m.al.Resolver(chaveOp("PROTECAO_RECRIADA", op))
	m.al.Resolver(chaveOp("PROTECAO_EM_ERRO", op))
	if op.Estado == dominio.PosicionadaSemProtecao || op.Estado == dominio.Entrando {
		m.mudar(op, dominio.Protegida)
	}
	m.publicar("PROTEGIDA", op, map[string]any{"preco_stop": p.Stop, "preco_limite": p.StopLim, "qtd": p.Qtd, "stop_origem": op.stopOrigem()})
	if op.zerarAposProtecao {
		// ENTRADA_TARDIA (A3): protegida, agora zera
		op.zerarAposProtecao = false
		m.iniciarSaida(op, "ENTRADA_TARDIA", "ENTRADA_TARDIA")
		return
	}
	if op.protecaoDesatualizada {
		m.ajustarProtecao(op)
	}
}

func (m *Motor) protecaoRejeitada(op *operacao, texto string) {
	if p := op.ultimaProtecao(); p != nil && p.recriada && !op.zerarAposProtecao {
		m.falhaProtecao(op, "1014 recriada rejeitada ("+texto+")")
		return
	}
	if op.zerarAposProtecao {
		op.zerarAposProtecao = false
		m.iniciarSaida(op, "ENTRADA_TARDIA", "ENTRADA_TARDIA")
		return
	}
	op.rejeicoesProtecao++
	if op.rejeicoesProtecao < 2 {
		m.al.Emitir("PROTECAO_REJEITADA", "", fmt.Sprintf("1014 rejeitada (%s), nova tentativa: operação %d", texto, op.OperacaoID), op.OperacaoID)
		op.retentativaProtEm = m.agora().Add(m.p.RetentativaProtecao)
		return
	}
	m.al.Emitir("PROTECAO_REJEITADA", "", fmt.Sprintf("1014 rejeitada de novo (%s): zerando a operação %d", texto, op.OperacaoID), op.OperacaoID)
	m.iniciarSaida(op, "PROTECAO_REJEITADA", "PROTECAO_REJEITADA")
}

// verificarInvariante (v1.1 P5): posição ≠ 0 e nenhuma ordem de saída viva ⇒ 1014 viva.
// Verificada a cada 1 s; violada por mais de 2 s → recria a 1014 + alerta crítico PROTECAO_RECRIADA.
// Pega qualquer caminho que deixe a posição sem proteção, previsto ou não.
func (m *Motor) verificarInvariante(agora time.Time) {
	for _, op := range m.ops {
		// v1.28 §3: a operação suspensa não recria nada (a stop cancelada fora é a sugestão da volta)
		violada := !op.Estado.Final() && op.SuspensaEm.IsZero() && op.posicao() != 0 && op.viva(dominio.Saida) == nil && op.viva(dominio.Protecao) == nil
		switch {
		case !violada:
			op.violacaoDesde = timeZero
		case op.violacaoDesde.IsZero():
			op.violacaoDesde = agora
		case agora.Sub(op.violacaoDesde) > 2*time.Second:
			op.violacaoDesde = timeZero
			m.falhaProtecao(op, "posição sem 1014 e sem saída viva há mais de 2 s")
		}
	}
}

// janelaRecriacao: uma 1014 recriada que dura isto zera o contador de tentativas (P8).
const janelaRecriacao = 30 * time.Second

// falhaProtecao (P8): a 1014 caiu sem pedido nosso (cancelada/expirada pelo PnT), a recriada foi
// rejeitada, ou a invariante achou a posição sem proteção. Recria na hora; até 2 recriações com
// menos de 30 s entre a falha e a recriação anterior; a terceira falha → PROTECAO_INSTAVEL e zera a
// posição (como a 3.4: posição sem proteção possível não fica aberta). Sem laço cria/cancela.
func (m *Motor) falhaProtecao(op *operacao, motivo string) {
	agora := m.agora()
	if !op.ultimaRecriacao.IsZero() && agora.Sub(op.ultimaRecriacao) >= janelaRecriacao {
		op.recriacoes = 0
	}
	if op.recriacoes >= 2 {
		op.recriacoes = 0
		m.al.Emitir("PROTECAO_INSTAVEL", chaveOp("PROTECAO_INSTAVEL", op),
			fmt.Sprintf("1014 instável (%s depois de 2 recriações em menos de %s): zerando a operação %d", motivo, janelaRecriacao, op.OperacaoID), op.OperacaoID)
		m.al.Resolver(chaveOp("PROTECAO_RECRIADA", op))
		m.iniciarSaida(op, "PROTECAO_INSTAVEL", "PROTECAO_INSTAVEL")
		return
	}
	op.recriacoes++
	op.ultimaRecriacao = agora
	m.recriarProtecao(op, motivo)
}

// recriarProtecao manda uma 1014 nova com o mesmo gatilho e limite da última (não depende do
// feed); sem 1014 anterior, calcula sobre o preço médio da entrada. Com ajuste do gestor (v1.4
// K1), o gatilho ajustado (o último pedido).
func (m *Motor) recriarProtecao(op *operacao, motivo string) {
	pos := op.posicao()
	lado := dominio.ParaZerar(pos)
	var ultima *ordem
	for _, o := range op.ordens {
		if o.Papel == dominio.Protecao && o.Stop != 0 && o.Lado == lado {
			ultima = o
		}
	}
	var stop, lim int64
	if ultima != nil && op.StopAjustado == 0 {
		stop, lim = ultima.Stop, ultima.StopLim
	} else {
		stop, lim = m.calcularStop(op, lado)
	}
	o := m.novaOrdem(op, dominio.Protecao, lado, abs(pos), pnt.EstrategiaStop)
	o.Stop, o.StopLim, o.Preco = stop, lim, lim
	o.origemStop = op.origemDoCalculo()
	o.recriada = true
	m.salvarOrdem(o)
	m.indexar(op, o)
	m.al.Resolver(chaveOp("PROTECAO_RECRIADA", op)) // uma recriação nova reabre o alerta
	m.al.Emitir("PROTECAO_RECRIADA", chaveOp("PROTECAO_RECRIADA", op),
		fmt.Sprintf("%s: 1014 recriada (tentativa %d; gatilho %d, limite %d), posição %d, operação %d", motivo, op.recriacoes, stop, lim, pos, op.OperacaoID), op.OperacaoID)
	m.enviarNova(op, o, func() {
		o.Estado = dominio.FalhaEnvio
		m.salvarOrdem(o)
	})
	slog.Info("PROTEÇÃO recriada", "clordid", o.ClOrdAtual, "stop", stop, "limite", lim, "qtd", o.Qtd)
}

// calcularStop: gatilho = o ajustado pelo gestor (v1.4 K1) ou médio ∓ stop_pts (arredondado para
// mais perto); limite = gatilho ∓ folga.
func (m *Motor) calcularStop(op *operacao, lado dominio.Lado) (stop, lim int64) {
	stop = op.StopAjustado
	if stop == 0 {
		stop = m.gatilhoPorPontos(op, lado, op.StopPts)
	}
	folga := decimal.NewFromInt(m.p.FolgaStop)
	if lado == dominio.Venda {
		return stop, m.abaixo(decimal.NewFromInt(stop).Sub(folga))
	}
	return stop, m.acima(decimal.NewFromInt(stop).Add(folga))
}

// ultimaProtecao: a 1014 mais recente da operação (viva ou não).
func (op *operacao) ultimaProtecao() *ordem {
	var r *ordem
	for _, o := range op.ordens {
		if o.Papel == dominio.Protecao {
			r = o
		}
	}
	return r
}

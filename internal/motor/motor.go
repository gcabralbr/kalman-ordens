// Package motor é o núcleo do serviço de ordens do Kalman. Todo o estado vive numa única
// goroutine: pedidos HTTP, mensagens FIX e o tick entram na mesma fila, em ordem (Parte 7.1).
//
// Regra de escopo: o motor não decide quando operar. Executa, protege, limita e registra.
package motor

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quickfixgo/quickfix"
	"github.com/shopspring/decimal"

	"gammaquant.com.br/kalman-ordens/internal/alerta"
	"gammaquant.com.br/kalman-ordens/internal/aovivo"
	"gammaquant.com.br/kalman-ordens/internal/config"
	"gammaquant.com.br/kalman-ordens/internal/dominio"
	"gammaquant.com.br/kalman-ordens/internal/flexscan"
	"gammaquant.com.br/kalman-ordens/internal/metricas"
	"gammaquant.com.br/kalman-ordens/internal/preco"
	"gammaquant.com.br/kalman-ordens/internal/pregao"
	"gammaquant.com.br/kalman-ordens/internal/relogio"
	"gammaquant.com.br/kalman-ordens/internal/repo"
	"gammaquant.com.br/kalman-ordens/internal/usuario"
	"gammaquant.com.br/kalman-ordens/pnt"
)

func init() { decimal.MarshalJSONWithoutQuotes = true }

// Envio é o que o motor precisa da sessão FIX.
type Envio interface {
	Enviar(*quickfix.Message) (int, error)
	Logado() bool
}

// Pedido é o corpo do POST /ordens (Parte 2.1). Modulo: o módulo do GQ que pede (v1.3 M2;
// opcional por enquanto, ausente = KALMAN).
type Pedido struct {
	Modulo     string `json:"modulo,omitempty"`
	OperacaoID *int64 `json:"operacao_id"`
	UID        *int   `json:"uid"`
	Papel      string `json:"papel"`
	Lado       string `json:"lado"`
	Qtd        *int   `json:"qtd"`
	StopPts    *int64 `json:"stop_pts"`
	Motivo     string `json:"motivo"`
	TsDecisao  string `json:"ts_decisao"`
	// Ambiente (SPEC-AMBIENTES-v1 §1): SIMULADOR ou REAL, o do login do usuário no GQ. Na entrada
	// escolhe a coluna do GQ e fica gravado na operação; na saída vale o gravado.
	Ambiente string `json:"ambiente,omitempty"`
	// v1.31: só na boleta do admin (modulo BOLETA): por = o uid do admin (obrigatório); conta e
	// corretora = o destino que o admin espera (opcionais, só na ENTRADA): têm de bater com a coluna
	// do GQ do uid, senão BOLETA_DESTINO_DIVERGENTE.
	Por       *int   `json:"por,omitempty"`
	Conta     string `json:"conta,omitempty"`
	Corretora string `json:"corretora,omitempty"`
	// v1.31: o preço limite da ENTRADA da boleta (pontos, múltiplo do tick); sem ele, a agressiva
	Preco *int64 `json:"preco,omitempty"`
	// F4 (SPEC-TECNICA-F4-QTD-N §6.1): só na ENTRADA, o teto de contratos do cliente (no Kalman, o
	// GESTAO_CONTRATOS_MAX_USUARIO vigente). Com ele, qtd ≤ qtd_max nos dois ambientes e o
	// LIMITE_QTD_ORDEM e os limites do uid não valem; sem ele, como antes.
	QtdMax *int `json:"qtd_max,omitempty"`
}

// Resposta é um objeto JSON.
type Resposta map[string]any

type pendencia int

const (
	semPendencia pendencia = iota
	pendCancel
	pendReplace
)

// ordem = persistido + volátil.
type ordem struct {
	dominio.Ordem
	// v1.28 §3: viva aqui e ausente na corretora na conciliação da volta do canal (operação suspensa)
	ausenteNaVolta bool
	// v1.13: 35=G enviados a esta 1014 (MaxReplaces 20771, padrão 100); no restart, recontados do
	// kalmanordemevento. reservaAvisada: PROTECAO_RESERVA_REPLACES já publicado.
	replaces         int
	reservaAvisada   bool
	pend             pendencia
	clPend           string
	pendDesde        time.Time
	cancelPendenteEm time.Time // cancel pendente confirmado pelo PnT (39=6): o 39=4 vem depois (v1.3 F2)
	qtdPend          int
	precoPend        int64
	stopPend         int64
	stopLimPend      int64
	// v1.19: a origem do gatilho enviado na 1014 nova (origemStop) e no replace pendente (origemPend)
	origemStop, origemPend string
	cancelarApos           bool
	cancelamentos          int
	ultimoCancel           time.Time
	enviada                time.Time
	pendenteDesde          time.Time
	alertouPendente        bool
	recriada               bool // 1014 recriada (P5/P8): rejeição conta no limite de recriações
	// estado de erro do PnT (39=7, v1.1 F14): desde quando, o texto 58, se o motor já agiu e se o
	// cancelamento foi por causa do erro (1014: recriar sob o limite da P8)
	// saída com replace recusado pela ordem já terminal no PnT (35=9 com 39=2/4/8, v1.3 I1): desde
	// quando (repreço suspenso), se o mass status já foi pedido e se ele não foi coerente
	// 1014 disparada no PnT (150=I 39=B com 20807>0, v1.3 J2): quando, e quanto já tinha executado
	disparadaEm  time.Time
	qtdNoDisparo int
	// v1.36.4: o último sinal de disparo ou execução da 1014 (150=I, 39=B, fill) desde o último aceite
	// (150=0/5); zero = nenhum. O disparadaEm exige 20807>0, que o PnT do REAL não manda
	sinalDisparoEm   time.Time
	recusaTerminalEm time.Time
	recusaTerminal39 string
	// v1.19: 35=9 com 39=2 sem o fill aplicado: o alerta adiado (sai se o fill não vier a tempo)
	recusaExecEm                      time.Time
	cancelTerminalEm                  time.Time // v1.36.2 §3.2: o cancel da entrada recusado por já ter terminado
	cancelTerminalTexto               string
	recusaExecCodigo, recusaExecTexto string
	saidaNoMass                       bool
	saidaSemFill                      bool
	emErroDesde                       time.Time
	erroTexto                         string
	erroTratado                       bool
	canceladaPorErro                  bool
	canceladaPorQtd                   bool  // F4 (E3): a corretora aceitou a edição com outra qtd; cancela e recria (com canceladaPorErro)
	decidirNoMass                     bool  // cancel da 1014 em erro rejeitado por outro motivo: o mass status decide (F17)
	seq                               int64 // ordem de criação neste processo (0 = carregada do banco)
	adiada                            bool  // entrada de um sinal aberto: sai quando ele fechar (v1.10 §6)
	retida                            bool  // mensagem retida pelo disjuntor de bolsa indisponível (v1.10 §9)
	// lote (v1.10 B): já gravada uma vez e a cópia da última gravação (para não regravar igual)
	persistida bool
	gravada    dominio.Ordem
	// métricas (v1.9 M), tempo real; zero = carregada do banco
	envioReal, aReal    time.Time
	mediuA, mediuAceite bool
	mediuFill           bool
}

func (o *ordem) viva() bool { return !o.Estado.Final() && o.Estado != dominio.Desconhecida }
func (o *ordem) posicao() int {
	return int(o.Lado) * o.QtdExec
}

// operacao = persistido + ordens + volátil.
type operacao struct {
	dominio.Operacao
	ordens              []*ordem
	semProtecaoDesde    time.Time
	cancelProtEm        time.Time
	saidaAposReplace    bool // v1.36.3 §4: a saída espera a resposta de um replace da 1014
	aguardandoStopDesde time.Time
	recusaExecutou      bool // v1.36.5 (D2): a recusa do cancel da 1014 disse que ela já executou (39=2)
	conferindoExec      bool // v1.36.5 (D2): o mass status já conferiu, antes de vender no fim do AGUARDANDO_STOP
	proximoRepreco      time.Time
	proximaSaidaEm      time.Time
	repreco             int
	continuarRepreco    bool // a próxima saída segue do repreço seguinte (saída cancelada em erro, F14)
	rejeicoesProtecao   int
	retentativaProtEm   time.Time
	furoDesde           time.Time
	furado              bool
	// v1.36.4 (STOP_SEM_DISPARO_S): a 1ª leitura do último além do gatilho semDisparoGatilho da 1014
	// sem sinal de disparo, e esse último; zero com um gatilho novo ou com o disparo
	semDisparoDesde       time.Time
	semDisparoGatilho     int64
	semDisparoPx          string
	semDisparo            bool          // o stop furado veio do verificarSemDisparo: a 1014 nunca disparou
	saidaEmLeilao         bool          // v1.18: SAIDA_EM_LEILAO emitido; volta a false com o status84 0
	saidaRep              *saidaReplace // saída por replace da 1014 em curso (v1.11; só em memória)
	saidaAposEntrada      bool
	encerramentoEm        time.Time
	motivoEncerramento    string
	textoEncerramento     string // v1.36.2: o 58 da corretora no ENTRADA_ENCERRADA (REJEITADA, REJEITADA_CORRETORA)
	zerarAposProtecao     bool
	protecaoDesatualizada bool
	saidaDivergente       bool
	congelada             bool
	violacaoDesde         time.Time // invariante de proteção violada desde
	zeradaEm              time.Time // virada de mão (v1.10 L); zero depois de um restart
	recriacoes            int       // recriações da 1014 na janela de 30 s (P8)
	ultimaRecriacao       time.Time
	// v1.28 §3 (canal.go): o que a conciliação da volta sugere (só em memória; recalculado a cada
	// conciliação), a confirmação de posição 0 esperando o cancel da stop, e a única ordem que pode
	// sair da operação suspensa (esse cancel)
	sugestao       string
	encerrandoFora bool
	porFora        string
	liberadas      map[*ordem]bool
	// lote (v1.10 B): já gravada uma vez e a cópia da última gravação
	persistida bool
	gravada    dominio.Operacao
}

type ultimoPreco struct {
	px decimal.Decimal
	em time.Time
}

// idDe: a identificação das ordens da operação — a conta congelada na entrada vai no 1 e no 116
// (como o PT faz), o 142 é da instância (v1.2 U4).
func (m *Motor) idDe(op *operacao) pnt.Identificacao {
	return pnt.Identificacao{Conta: op.Conta, Bolsa: m.p.Bolsa, OnBehalfOfSubID: op.Conta, SenderLocationID: m.p.SenderLocationID,
		RobotID: m.p.RobotID, EnteringFirm: m.p.EnteringFirm}
}

// divergenteOp (v1.2 S2): a posição está num contrato que deixou de ser o vigente (o da fonte de
// preço do conector da operação).
func (m *Motor) divergenteOp(op *operacao) bool {
	v := m.vigenteDo(op.conector())
	return v != "" && op.Simbolo != "" && op.Simbolo != v
}

// conector da operação (SPEC-FLEXSCAN-v1): o do destino congelado na entrada.
func (op *operacao) conector() string { return dominio.ConectorDe(op.Conector) }

// envioDo: a sessão do conector (nil = não configurada).
// envioDo: o envio de um canal (v1.30: "PNT", "FLEXSCAN" ou "FLEXSCAN:<NOME>").
func (m *Motor) envioDo(chave string) Envio {
	if chave == dominio.ConectorPnT {
		return m.fix
	}
	if c := m.canalFlxDe(chave); c != nil && c.e != nil {
		return c.e
	}
	return nil
}

// logado: o conector tem sessão (FIX logada; Flexscan com token válido).
func (m *Motor) logado(con string) bool {
	e := m.envioDo(con)
	return e != nil && e.Logado()
}

// algumLogado: ao menos um conector com sessão (conciliação e ações de tempo andam).
func (m *Motor) algumLogado() bool {
	if m.logado(dominio.ConectorPnT) {
		return true
	}
	for _, c := range m.flxs {
		if m.logado(c.chave) {
			return true
		}
	}
	return false
}

// fonteFlxPropria: a Flexscan tem fonte de preço própria (PRECOS_URL_FLEXSCAN diferente).
func (m *Motor) fonteFlxPropria(con string) bool {
	return con == dominio.ConectorFlexscan && m.precosFlx != nil
}

// precosDo: a fonte de preço do conector (SPEC-FLEXSCAN-v1: PnT da HML → 9096, D-1; Flexscan no
// simulador → 9090, D0; em produção, a mesma).
func (m *Motor) precosDo(con string) preco.Fonte {
	if m.fonteFlxPropria(con) {
		return m.precosFlx
	}
	return m.precos
}

// vigenteDo: o contrato vigente na fonte do conector.
func (m *Motor) vigenteDo(con string) string {
	if m.fonteFlxPropria(con) {
		return m.vigenteFlx
	}
	return m.vigente
}

// chaveUltimo: m.ultimos é por ticker e por fonte (a do PnT e a da Flexscan podem ser de dias
// diferentes na HML).
func (m *Motor) chaveUltimo(con, ticker string) string {
	if m.fonteFlxPropria(con) {
		return "FLEXSCAN|" + ticker
	}
	return ticker
}

func (op *operacao) posicao() int {
	if op.Estado == dominio.EncerradaFora {
		return 0 // v1.28 §3: zerada fora do sistema (confirmada pelo admin)
	}
	s := 0
	for _, o := range op.ordens {
		s += o.posicao()
	}
	return s
}

func (op *operacao) viva(p dominio.Papel) *ordem {
	var r *ordem
	for _, o := range op.ordens {
		if o.Papel == p && o.viva() {
			r = o
		}
	}
	return r
}

func (op *operacao) qtd(f func(*ordem) bool) int {
	n := 0
	for _, o := range op.ordens {
		if f(o) {
			n += o.QtdExec
		}
	}
	return n
}

func (op *operacao) qtdEntrada() int {
	return op.qtd(func(o *ordem) bool { return o.Papel == dominio.Entrada })
}
func (op *operacao) qtdSaida() int {
	return op.qtd(func(o *ordem) bool { return o.Papel != dominio.Entrada })
}

func (op *operacao) medio(entrada bool) (decimal.Decimal, bool) {
	soma, q := decimal.Zero, 0
	for _, o := range op.ordens {
		if (o.Papel == dominio.Entrada) == entrada && o.QtdExec > 0 {
			soma = soma.Add(o.PrecoMedio.Mul(decimal.NewFromInt(int64(o.QtdExec))))
			q += o.QtdExec
		}
	}
	if q == 0 {
		return decimal.Zero, false
	}
	return soma.Div(decimal.NewFromInt(int64(q))).Round(4), true
}

func (op *operacao) pnlRealizado() decimal.Decimal {
	pe, ok1 := op.medio(true)
	ps, ok2 := op.medio(false)
	q := op.qtdSaida()
	if e := op.qtdEntrada(); e < q {
		q = e
	}
	if !ok1 || !ok2 || q == 0 {
		return decimal.Zero
	}
	return ps.Sub(pe).Mul(decimal.NewFromInt(int64(q) * int64(op.Lado)))
}

func (op *operacao) pnlAberto(ultimo decimal.Decimal) decimal.Decimal {
	pos := op.posicao()
	pe, ok := op.medio(true)
	if pos == 0 || !ok {
		return decimal.Zero
	}
	return ultimo.Sub(pe).Mul(decimal.NewFromInt(int64(pos)))
}

func (op *operacao) proximoN(p dominio.Papel) int {
	if op.ContadorN == nil {
		op.ContadorN = map[string]int{}
	}
	op.ContadorN[p.String()]++
	return op.ContadorN[p.String()]
}

// clordid: KM-<papel>-<operacao_id>-<n> no KALMAN (como sempre); nos outros módulos o nome vem
// depois do KM- (KM-PT-E-…), para o ClOrdID não colidir entre operações de mesmo operacao_id
// (v1.3 M3; a v2 troca por um prefixo por módulo).
func (op *operacao) clordid(p dominio.Papel, n int) string {
	if op.Modulo != dominio.ModuloPadrao {
		return fmt.Sprintf("KM-%s-%s-%d-%d", op.Modulo, p, op.OperacaoID, n)
	}
	return fmt.Sprintf("KM-%s-%d-%d", p, op.OperacaoID, n)
}

// ladoUID: a última entrada de um uid em cada sentido (LIMITE_INTERVALO_UID_S).
type ladoUID struct {
	uid  int
	lado dominio.Lado
}

// chaveOperacao: a operação é única por (módulo, operacao_id) (v1.3 M1).
type chaveOperacao struct {
	modulo string
	id     int64
}

// modulo do pedido: ausente = KALMAN.
func (p Pedido) modulo() string {
	if p.Modulo == "" {
		return dominio.ModuloPadrao
	}
	return p.Modulo
}

// operacaoDo: a operação do pedido (módulo e operacao_id), ou nil.
func (m *Motor) operacaoDo(p Pedido) *operacao {
	if p.OperacaoID == nil {
		return nil
	}
	return m.porOp[chaveOperacao{p.modulo(), *p.OperacaoID}]
}

// Parada (Parte 6).
type Parada struct {
	Modo   string `json:"modo"`
	Origem string `json:"origem"`
	Motivo string `json:"motivo"`
	Por    int    `json:"por,omitempty"` // uid do admin (v1.7 A2)
	Desde  string `json:"desde"`
}

// Motor.
type Motor struct {
	// amb (SPEC-AMBIENTES-v1 §2, v1.26): o ambiente desta instância; os conectores, a posição, a
	// parada e os limites são dele. Os IDs são atribuídos num contador comum às instâncias.
	amb   string
	ids   *contadorIDs
	donos *sync.Map // chaveOperacao → ambiente da instância dona (comum às instâncias; servico.go)
	// v1.35 (aprovacao.go): o avaliador das aprovações do REAL roda numa instância só (a principal,
	// avalHost; aval != nil nela); realInst é a instância REAL (nil sem o REAL permitido)
	aval     *avaliador
	avalHost *Motor
	realInst *Motor
	// as recusas por estado já avisadas (uid:estado:versão), uma vez cada
	avisosEstado map[string]bool
	// v1.36: as operações abertas (id interno) cuja entrada duplicada já alertou UID_COM_OPERACAO_ABERTA
	avisosOpAberta map[int64]bool
	// v1.36 §3.1: o que a máquina atenderia no REAL (do env), na instância que não é a REAL
	rgRealEnv *usuario.RegrasReal
	p         config.Parametros
	rel       relogio.Relogio
	repo      repo.Repositorio
	precos    preco.Fonte
	// FONTE_DEGRADADA e MERCADO_TRAVADO (fonte.go)
	fonte estadoFonte
	fix   Envio
	// SPEC-FLEXSCAN-v1: o conector Flexscan (a ponte REST, com a mesma interface da sessão FIX) e a
	// fonte de preço dele (PRECOS_URL_FLEXSCAN; nil = a mesma do PnT), com o contrato vigente e o
	// FONTE_DEGRADADA dela
	// v1.30 (canais_flexscan.go): as pontes Flexscan da instância (a única, ou uma por corretora)
	flxs []*canalFlx
	// v1.28 §3 (canal.go): desde quando cada conector está fora do ar, e o motivo da última queda
	canais     map[string]*estadoCanal
	quedas     map[string]string
	pregao     *pregao.Calendario // dia de pregão (a janela do FONTE_DEGRADADA)
	precosFlx  preco.Fonte
	vigenteFlx string
	// v1.21: as URLs do /precos/atual (o /saude mostra a da fonte da Flexscan)
	urlPrecos, urlPrecosFlx string
	fonteFlx                estadoFonte
	al                      *alerta.Alertas
	p0, p1, p2              chan func() // entrada por prioridade (volta.go)
	fim                     chan struct{}

	v              *estadoVolta    // o que a volta acumula até o commit
	esperandoTaxa  []envioPendente // esperando o limitador de taxa (entradas) ou a próxima volta (maxEnviosPorVolta)
	voltaAgendada  bool
	tokens         float64
	tokensEm       time.Time
	chegadas       sync.Map        // ClOrdID → chegada à sessão (relógio do motor)
	chegadaMass    atomic.Int64    // última resposta de mass status chegada à sessão (UnixNano, relógio do motor)
	execVistos     map[string]bool // fills (37, 17) já aplicados hoje
	usuarios       *cacheUsuarios
	respostaAtual  *respostaPendente
	versaoFills    int64 // muda a cada fill aplicado (agregados do resultado do dia)
	logonsTratados int   // testes: logons já tratados pelo motor
	agregado       agregadoDia

	dia         string
	ops         []*operacao
	porOp       map[chaveOperacao]*operacao
	porClOrd    map[string]*ordem
	por37       map[string]*ordem
	donoDa      map[*ordem]*operacao
	clordPorSeq map[int]string
	parada      *Parada
	divergente  bool
	// v1.19: o conector da mensagem em processamento (FLEXSCAN dentro do processarFlexscan; vazio = PnT)
	conectorMsg string
	vigente     string                 // ticker do /precos/atual: o contrato das entradas (v1.2 S1)
	ultimos     map[string]ultimoPreco // último preco conhecido por ticker (B5.c com a posição em outro)
	proxConfere time.Time              // próxima conferência da conta das posições abertas (U4)

	ultimaEntrada time.Time
	entradasRec   []time.Time
	// limites por uid (v1.10 L)
	entradasUID      map[int][]time.Time
	ultimaEntradaUID map[ladoUID]time.Time
	ultimaOpUID      map[int]*operacao
	enviosRec        []time.Time
	recusasLimite    []time.Time
	entradasHoje     map[string]int // por módulo (v1.33 §2): LIMITE_ENTRADAS_DIA vale para cada um
	zeragemFeita     bool
	jaLogou          bool
	presaDesde       time.Time // primeiro logon recusado pelo PnT ("already logged on") desde o último logon
	presaTexto       string
	conciliando      bool
	massReqIDs       map[string]bool // os 584 do mass status em curso (um AF por conta)
	massUltima       time.Time
	massTentativas   int
	massProxima      time.Time
	massRespostas    []*pnt.Mensagem // nil = ordem de outro (PT)
	massChegadas     []time.Time     // quando cada resposta chegou (o registro usa este horário)
	processadas      int64
	seqOrdens        int64
	proxInvariante   time.Time
	massCorte        int64                 // ordens com seq até aqui existiam quando o mass status foi pedido
	massEstado       map[string]*massConta // por 584 (v1.10 C6)
	massCom911       bool                  // alguma resposta trouxe 911/912: fecha pela contagem
	massSemSessao    map[string]bool       // conectores sem sessão no pedido: as ordens deles não são julgadas

	// POST /sinais (v1.10 §6): os sinais em memória, o contador k por módulo e o sinal da parte em
	// tratamento (pedirEntrada / pedirSaida adiam o envio)
	sinais     map[chaveSinal]*sinal
	sinalK     map[string]int64
	sinalAtual *sinal
	cache      *cacheFatia // agregados da fatia em tratamento (sinais.go)
	// partes de sinal na fila do motor ou em tratamento (as goroutines HTTP somam)
	muSinaisFila sync.Mutex
	sinaisFila   map[chaveSinal]int

	// métricas (v1.9 M), tempo real: o pedido HTTP e a mensagem FIX em tratamento
	pedidoEm     time.Time
	pedidoRotulo string
	chegadaFIX   time.Time

	// monitor ao vivo da sessão (GET /sessao/ao-vivo): o buffer das mensagens no fio e a parada
	// vista no último tick (a consulta não passa pela fila do motor)
	aoVivo      *aovivo.Monitor
	paradaVista atomic.Pointer[Parada]
	// disjuntor de bolsa indisponível (disjuntor.go); bolsaVista: desde quando (UnixNano), para o
	// /sessao/ao-vivo
	bolsa      disjuntor
	bolsaVista atomic.Int64

	// GET /pnt/ordens (v1.7 C): a consulta em curso e a última (intervalo mínimo)
	consulta         *consultaPnT
	ultimaConsulta   Resposta
	ultimaConsultaEm time.Time

	// v1.33 (só observação, para os roteiros): os itens postos nas filas, os que já tiveram a volta
	// fechada (iguais = o motor parado), os da volta em curso e os pedidos HTTP que já entraram
	naFila, feitos, pedidosHTTP atomic.Int64
	itensVolta                  int64
}

// Novo cria o motor de um ambiente só (não inicia): o dos conectores da configuração (o REAL na
// equivalência ORDENS_AMBIENTE=PRODUCAO; senão o SIMULADOR).
func Novo(c config.Config, rel relogio.Relogio, r repo.Repositorio, f preco.Fonte, n alerta.Notificador) *Motor {
	amb := dominio.AmbienteSimulador
	if a, _, _ := c.LerAmbientes(); a.Legado == config.LegadoProducao {
		amb = dominio.AmbienteReal
	}
	return NovoNoAmbiente(amb, c, rel, r, f, n)
}

// NovoNoAmbiente cria a instância do ambiente (não inicia). c é a visão do ambiente
// (config.Visao). Fora da equivalência, o texto dos alertas do REAL leva "[REAL] ".
func NovoNoAmbiente(amb string, c config.Config, rel relogio.Relogio, r repo.Repositorio, f preco.Fonte, n alerta.Notificador) *Motor {
	p := c.Parametros()
	if amb == dominio.AmbienteReal && p.Amb.Legado == "" && n != nil {
		n = comPrefixo{n, "[REAL] "}
	}
	m := &Motor{
		amb: amb, ids: &contadorIDs{}, donos: &sync.Map{},
		p: p, rel: rel, repo: repo.Medir(r), precos: f,
		ultimos: map[string]ultimoPreco{}, canais: map[string]*estadoCanal{}, quedas: map[string]string{}, massReqIDs: map[string]bool{},
		p0: make(chan func(), capFilaP0), p1: make(chan func(), capFilaP1), p2: make(chan func(), capFilaP2),
		fim:         make(chan struct{}),
		execVistos:  map[string]bool{},
		v:           &estadoVolta{opsSujas: map[*operacao]bool{}, ordensSujas: map[*ordem]bool{}},
		usuarios:    novoCacheUsuarios(),
		sinais:      map[chaveSinal]*sinal{},
		sinalK:      map[string]int64{},
		sinaisFila:  map[chaveSinal]int{},
		aoVivo:      aovivo.Novo(rel),
		entradasUID: map[int][]time.Time{}, ultimaEntradaUID: map[ladoUID]time.Time{}, ultimaOpUID: map[int]*operacao{}, entradasHoje: map[string]int{},
		fonte:    estadoFonte{chave: "FONTE_DEGRADADA", chaveTravado: "MERCADO_TRAVADO"},
		fonteFlx: estadoFonte{chave: "FONTE_DEGRADADA:FLEXSCAN", chaveTravado: "MERCADO_TRAVADO:FLEXSCAN", prefixo: "[flexscan] "},
	}
	m.al = alerta.Novo(n, m.publicarAlerta, rel, p.RepeticaoAlerta)
	m.pregao = pregao.Novo(p.FeriadosArq, relogio.Fuso)
	m.al.Espacar(p.RepeticaoAlertaCurta, p.RepeticaoAlertaLonga)
	metricas.DefinirFilas(func() [3]int { return [3]int{len(m.p0), len(m.p1), len(m.p2)} }, capFilaP0+capFilaP1+capFilaP2)
	return m
}

// AoVivo: o monitor da sessão — a camada de sessão manda cada mensagem do fio a ele
// (pnt.ConfigSessao.Espelho = m.AoVivo().Registrar).
func (m *Motor) AoVivo() *aovivo.Monitor { return m.aoVivo }

// ConsultarAoVivo (GET /sessao/ao-vivo): da memória, sem a fila do motor — responde mesmo com o
// motor ocupado. A parada é a do último tick (até 100 ms).
func (m *Motor) ConsultarAoVivo(desde int64, limite int) map[string]any {
	var parada any
	if p := m.paradaVista.Load(); p != nil {
		parada = p
	}
	f := len(m.p0) + len(m.p1) + len(m.p2)
	var bolsa time.Time
	if n := m.bolsaVista.Load(); n != 0 {
		bolsa = time.Unix(0, n)
	}
	return m.aoVivo.Consultar(desde, limite, aovivo.Estado{Logada: m.fix != nil && m.fix.Logado(), Fila: f, Parada: parada, BolsaIndisponivelDesde: bolsa})
}

// ConferirFeriados: o arquivo de feriados (a partida registra o resultado).
func (m *Motor) ConferirFeriados() (int, error) { return m.pregao.Conferir() }

// Usar liga a sessão FIX.
// Com PNT_DESLIGADO a sessão é ignorada: o PnT fica sem conector (logado falso, nada enviado).
func (m *Motor) Usar(e Envio) {
	if m.p.PnTDesligado {
		return
	}
	m.fix = e
}

// UsarFlexscan liga o conector Flexscan (a ponte REST).
// DefinirURLsPrecos (v1.21): as URLs das fontes, só para o /saude (flx vazia = fonte única).
func (m *Motor) DefinirURLsPrecos(pnt, flx string) { m.urlPrecos, m.urlPrecosFlx = pnt, flx }

// UsarPrecosFlexscan: a fonte de preço própria do conector Flexscan (PRECOS_URL_FLEXSCAN).
func (m *Motor) UsarPrecosFlexscan(f preco.Fonte) { m.precosFlx = f }

// Iniciar carrega o estado do dia (Parte 7.3) e o cache de usuários, e sobe a goroutine do motor.
func (m *Motor) Iniciar() error {
	if err := m.carregarDia(); err != nil {
		return err
	}
	m.carregarUsuarios()
	m.verQuarentena()
	m.verParada()
	m.recarregarTrafegoFlexscan()
	go m.laco()
	return nil
}

// recarregarTrafegoFlexscan (28/10): as trocas do dia com a Flexscan voltam ao buffer do
// /flexscan/trafego (antes do login da ponte). Falha de leitura não impede a partida: só log.
// v1.30: o de cada ponte, só com as trocas dela (o canal do evento).
func (m *Motor) recarregarTrafegoFlexscan() {
	for _, c := range m.flxs {
		t, ok := c.e.(interface{ CarregarTrafego([]repo.EventoFIX) int })
		if !ok {
			continue
		}
		de, ate, err := Dia(m.dia)
		if err == nil {
			var evs []repo.EventoFIX
			if evs, err = m.repo.EventosFlexscanEntre(de, ate, 4*flexscan.CapacidadeTrafego, m.amb, c.nome); err == nil {
				slog.Info("flexscan: tráfego do dia recarregado", "canal", c.chave, "eventos", len(evs), "linhas", t.CarregarTrafego(evs))
				continue
			}
		}
		slog.Warn("flexscan: tráfego do dia não recarregado", "canal", c.chave, "erro", err)
	}
}

// canalTrafego (v1.30): a ponte do /flexscan/trafego — a única (sem ?corretora=), ou a da corretora
// pedida (no modo por corretora, obrigatória). nil sem erro = a instância não tem Flexscan.
// ErrCorretora: o ?corretora= do tráfego não serve nesta instância (400).
var ErrCorretora = errors.New("corretora")

func (m *Motor) canalTrafego(corretora string) (*canalFlx, error) {
	if !m.temFlexscan() {
		return nil, nil
	}
	if !m.porCorretora() {
		if corretora != "" {
			return nil, fmt.Errorf("%w %q: esta instancia tem uma ponte Flexscan so (sem REAL_FLEXSCAN_CORRETORAS)", ErrCorretora, corretora)
		}
		return m.flxs[0], nil
	}
	var nomes []string
	for _, c := range m.flxs {
		if c.nome == corretora {
			return c, nil
		}
		nomes = append(nomes, c.nome)
	}
	return nil, fmt.Errorf("%w %q: use ?corretora= com uma de %v", ErrCorretora, corretora, nomes)
}

// recontarReplaces (v1.13): os 35=G já enviados a cada 1014 viva, do kalmanordemevento.
func (m *Motor) recontarReplaces() {
	porID := map[int64]*ordem{}
	var ids []int64
	for _, op := range m.ops {
		for _, o := range op.ordens {
			if o.Papel == dominio.Protecao && o.viva() {
				porID[o.ID] = o
				ids = append(ids, o.ID)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	evs, err := m.repo.EventosFIXDasOrdens(ids)
	if err != nil {
		slog.Error("recontagem dos replaces da 1014 falhou", "erro", err)
		return
	}
	for _, e := range evs {
		if o := porID[e.OrdemID]; o != nil && e.Direcao == "ENV" && e.MsgType == "G" {
			o.replaces++
		}
	}
	for _, o := range porID {
		o.reservaAvisada = o.replaces >= m.p.Replaces1014Max-m.p.Replaces1014Reserva
	}
}

// verQuarentena (v1.13): com linha da quarentena do banco não resolvida, o estado gravado pode estar
// atrás do real (a linha que não gravou): sobe em PARADA (BLOQUEAR) com alerta crítico, até a
// resolução pela CLI (kalman-ordens quarentena) e o POST /retomar.
func (m *Motor) verQuarentena() {
	qs, err := m.repo.QuarentenaPendente()
	if err != nil {
		slog.Error("quarentena: leitura falhou", "erro", err)
		return
	}
	if len(qs) == 0 {
		return
	}
	ids := make([]string, 0, len(qs))
	for _, q := range qs {
		ids = append(ids, fmt.Sprintf("%d (%s)", q.ID, q.Tabela))
	}
	texto := fmt.Sprintf("%d linha(s) na quarentena do banco sem resolução: %s; subindo em PARADA até a revisão (kalman-ordens quarentena listar/resolver) e o POST /retomar",
		len(qs), strings.Join(ids, ", "))
	m.al.Emitir("BANCO_QUARENTENA", "BANCO_QUARENTENA", texto, 0)
	if m.parada == nil {
		m.ativarParada("BLOQUEAR", "QUARENTENA", "linha(s) na quarentena do banco")
	}
}

// Parar encerra a goroutine (não mexe em nada no PnT), depois de fechar a volta em curso.
func (m *Motor) Parar() {
	done := make(chan struct{})
	m.naFila.Add(1)
	m.p0 <- func() { m.aposVolta(func() { close(done) }) }
	<-done
	close(m.fim)
}

func (m *Motor) protegido(f func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("pânico no motor", "erro", r, "pilha", string(debug.Stack()))
			m.al.Emitir("ERRO_INTERNO", "ERRO_INTERNO", fmt.Sprint(r), 0)
		}
	}()
	f()
}

// Fazer roda f na goroutine do motor e espera o fim da volta (commit e envio feitos).
func (m *Motor) Fazer(f func()) { m.fazerComo("outro", f) }

func (m *Motor) fazerComo(origem string, f func()) {
	done := make(chan struct{})
	m.entrar(origem, func() {
		f()
		m.aposVolta(func() { close(done) })
	})
	<-done
}

// entrar põe f na fila da classe da origem (P0: fix, tick, outro; P1: http_saida; P2:
// http_entrada), medindo a espera (fila_espera_segundos{origem}).
func (m *Motor) entrar(origem string, f func()) {
	t0 := time.Now()
	m.naFila.Add(1)
	if classeDaOrigem(origem) != classeP0 {
		m.pedidosHTTP.Add(1)
	}
	m.filaDa(classeDaOrigem(origem)) <- func() {
		metricas.FilaEspera.Observar(time.Since(t0).Seconds(), origem)
		f()
	}
}

// entrarPedido: um pedido HTTP — ENTRADA em P2, o resto em P1; a primeira mensagem FIX que ele
// causar mede pedido_ate_envio.
func (m *Motor) entrarPedido(pedido string, f func()) {
	t0 := time.Now()
	origem := "http_saida"
	if pedido == "ENTRADA" {
		origem = "http_entrada"
	}
	m.entrar(origem, func() {
		m.pedidoEm, m.pedidoRotulo = t0, pedido
		defer func() { m.pedidoEm = timeZero }()
		f()
	})
}

// entrarFIX: uma mensagem do PnT (P0); a 1014 que um fill de entrada causar mede a espera desde a
// chegada (protecao_fill_ate_envio_segundos).
func (m *Motor) entrarFIX(f func()) {
	t0 := time.Now()
	m.entrar("fix", func() {
		m.chegadaFIX = t0
		defer func() { m.chegadaFIX = timeZero }()
		f()
	})
}

// Tick roda as verificações dependentes de tempo e espera (o executor e o relógio real chamam).
func (m *Motor) Tick() { m.fazerComo("tick", m.tick) }

// TickAssincrono enfileira o tick sem esperar (testes: o relógio anda com o motor travado).
func (m *Motor) TickAssincrono() { m.entrar("tick", m.tick) }

// LogonsTratados: quantos logons o motor já tratou (testes: o executor espera o logon chegar ao
// motor, não só à sessão).
func (m *Motor) LogonsTratados() int {
	var n int
	m.Fazer(func() { n = m.logonsTratados })
	return n
}

// Processadas conta mensagens FIX de aplicação já tratadas pelo motor (testes).
func (m *Motor) Processadas() int64 {
	var n int64
	m.Fazer(func() { n = m.processadas })
	return n
}

// Pedir trata um POST /ordens e espera o resultado.
func (m *Motor) Pedir(p Pedido) Resposta { return <-m.PedirAssincrono(p) }

// respostaPendente: a resposta HTTP do pedido em tratamento, entregue depois do commit e do envio;
// uma falha de envio na mesma volta ainda a muda (ENVIO_FALHOU).
type respostaPendente struct {
	r        Resposta
	entregue bool
}

// PedirAssincrono enfileira o pedido; o resultado chega no canal no fim da volta, antes da gravação
// (v1.22) e depois do envio da 1014 e da saída.
// Quem desiste de esperar (503) não cancela nada: o motor processa o pedido do mesmo jeito.
func (m *Motor) PedirAssincrono(p Pedido) <-chan Resposta {
	ch := make(chan Resposta, 1)
	m.entrarPedido(p.Papel, func() {
		rp := &respostaPendente{}
		m.respostaAtual = rp
		rp.r = m.pedir(p)
		m.respostaAtual = nil
		m.responder(func() { rp.entregue = true; ch <- rp.r })
	})
	return ch
}

// Enfileirar roda f na goroutine do motor sem esperar (testes: simular motor lento).
func (m *Motor) Enfileirar(f func()) { m.naFila.Add(1); m.p0 <- f }

// Parado (v1.33, testes): nada na fila nem em curso — tudo o que entrou já teve a volta fechada
// (commit, envios e respostas). Lê os feitos antes: um item que entre entre as duas leituras deixa
// os números diferentes (nunca um "parado" falso).
func (m *Motor) Parado() bool {
	f := m.feitos.Load()
	return m.naFila.Load() == f
}

// PedidosHTTP (v1.33, testes): quantos pedidos HTTP (P1 e P2) já entraram na fila do motor.
func (m *Motor) PedidosHTTP() int64 { return m.pedidosHTTP.Load() }

func (m *Motor) pedir(p Pedido) Resposta {
	if p.Modulo != "" && !dominio.ModuloValido(p.Modulo) {
		return m.recusar(p, simples("CAMPO_INVALIDO", fmt.Sprintf("modulo %q inválido (2 a 8 letras maiúsculas e dígitos)", p.Modulo)))
	}
	if r := camposDaBoleta(p); r != nil {
		return m.recusar(p, r)
	}
	if r, ok := m.repetido(p); ok {
		return r
	}
	var r Resposta
	var rec *recusa
	switch p.Papel {
	case "ENTRADA":
		r, rec = m.pedirEntrada(p)
	case "SAIDA":
		r, rec = m.pedirSaida(p)
	default:
		rec = simples("CAMPO_INVALIDO", "papel deve ser ENTRADA ou SAIDA")
	}
	if rec != nil {
		r = m.recusar(p, rec)
	}
	m.guardarOriginal(p, r)
	return r
}

// impressao: o pedido canônico (todos os campos), para comparar reenvios. "modulo":"KALMAN" e
// sem modulo são o mesmo pedido (e o mesmo de antes da v1.3 M2).
func impressao(p Pedido) string {
	if p.Modulo == dominio.ModuloPadrao {
		p.Modulo = ""
	}
	b, _ := json.Marshal(p)
	return string(b)
}

// repetido: mesmo (modulo, operacao_id, papel) já existente. Idêntico → resultado original + repetido=true +
// estado atual, sem alerta. Diferente → DUPLICADA + alerta (bug no gestor).
func (m *Motor) repetido(p Pedido) (Resposta, bool) {
	op := m.operacaoDo(p)
	if op == nil {
		return nil, false
	}
	var pedido, resposta string
	switch p.Papel {
	case "ENTRADA":
		pedido, resposta = op.PedidoEntrada, op.RespostaEntrada
	case "SAIDA":
		pedido, resposta = op.PedidoSaida, op.RespostaSaida
	default:
		return nil, false
	}
	if pedido == "" {
		return nil, false
	}
	if p.Papel == "ENTRADA" {
		// §1.2: a entrada repetida com outro ambiente é AMBIENTE_DIVERGENTE (antes do conteúdo)
		if amb, r := m.ambienteDoPedido(p.Ambiente); r == nil && amb != dominio.AmbienteDe(op.Ambiente) {
			return m.recusar(p, simples("AMBIENTE_DIVERGENTE", fmt.Sprintf("operação já recebida no %s", dominio.AmbienteDe(op.Ambiente)))), true
		}
	}
	if pedido != impressao(p) {
		m.al.Emitir("DUPLICADA_DIFERENTE", "", fmt.Sprintf("%s repetida com conteúdo diferente: operação %d (%s)", p.Papel, op.OperacaoID, op.Modulo), op.OperacaoID)
		return m.recusar(p, simples("DUPLICADA", "operação já recebida com outro conteúdo")), true
	}
	r := Resposta{}
	_ = json.Unmarshal([]byte(resposta), &r)
	r["repetido"] = true
	r["estado_atual"] = m.descrever(op)
	return r, true
}

// guardarOriginal grava pedido e resposta quando o (modulo, operacao_id, papel) passa a existir.
// Entrada: sempre que a operação foi criada (aceita ou ENVIO_FALHOU). Saída: só aceita.
func (m *Motor) guardarOriginal(p Pedido, r Resposta) {
	op := m.operacaoDo(p)
	if op == nil {
		return
	}
	b, _ := json.Marshal(r)
	switch {
	case p.Papel == "ENTRADA" && op.PedidoEntrada == "":
		op.PedidoEntrada, op.RespostaEntrada = impressao(p), string(b)
	case p.Papel == "SAIDA" && op.PedidoSaida == "" && r["aceito"] == true:
		op.PedidoSaida, op.RespostaSaida = impressao(p), string(b)
	default:
		return
	}
	m.salvarOp(op)
}

// AtivarParada (POST /parada). por: uid do admin (v1.7 A2; 0 = não informado, ex.: a CLI).
func (m *Motor) AtivarParada(modo, origem, motivo string, por int) Resposta {
	var r Resposta
	m.Fazer(func() {
		if modo != "BLOQUEAR" && modo != "ZERAR" {
			r = Resposta{"aceito": false, "codigo": "CAMPO_INVALIDO", "motivo": "modo deve ser BLOQUEAR ou ZERAR"}
			return
		}
		if rec := motivoLongo(motivo, dominio.MaxMotivoAdmin); rec != nil {
			r = Resposta{"aceito": false, "codigo": rec.codigo, "motivo": rec.motivo}
			return
		}
		m.publicar("ADMIN_ACAO", nil, map[string]any{"acao": "PARADA", "modo": modo, "origem": origem, "motivo": motivo, "por": porOuNulo(por)})
		m.ativarParada(modo, origem, motivoComPor(motivo, por))
		m.parada.Motivo, m.parada.Por = motivo, por
		if b, err := json.Marshal(m.parada); err == nil {
			m.gravarEstado("parada", string(b))
		}
		r = Resposta{"aceito": true, "codigo": "PARADA_ATIVA", "motivo": "parada " + m.parada.Modo + " ativa", "parada": m.parada}
	})
	return r
}

func porOuNulo(por int) any {
	if por <= 0 {
		return nil
	}
	return por
}

// motivoComPor: o texto do alerta PARADA/RETOMADA leva quem pediu.
func motivoComPor(motivo string, por int) string {
	if por <= 0 {
		return motivo
	}
	return fmt.Sprintf("%s (por %d)", motivo, por)
}

// Retomar (POST /retomar). Sempre manual. por: uid do admin (v1.7 A2).
func (m *Motor) Retomar(origem, motivo string, por int) Resposta {
	var recusa Resposta
	m.Fazer(func() {
		if qs, err := m.repo.QuarentenaPendente(); err == nil && len(qs) > 0 {
			// v1.13: a parada da quarentena só sai depois da resolução das linhas
			recusa = Resposta{"aceito": false, "codigo": "QUARENTENA_PENDENTE",
				"motivo": fmt.Sprintf("%d linha(s) na quarentena do banco sem resolucao (kalman-ordens quarentena listar/resolver)", len(qs))}
			return
		}
		m.publicar("ADMIN_ACAO", nil, map[string]any{"acao": "RETOMAR", "origem": origem, "motivo": motivo, "por": porOuNulo(por)})
		motivo = motivoComPor(motivo, por)
		antes := m.parada
		m.parada = nil
		m.divergente = false
		for _, op := range m.ops {
			op.Divergente = false
			m.salvarOp(op)
		}
		m.gravarEstado("parada", "")
		m.al.Resolver("DIVERGENTE")
		m.al.Emitir("RETOMADA", "", fmt.Sprintf("retomado por %s: %s (estava: %+v)", origem, motivo, antes), 0)
		m.al.Resolver("BANCO_QUARENTENA")
	})
	if recusa != nil {
		return recusa
	}
	return Resposta{"aceito": true, "codigo": "RETOMADO", "motivo": "parada retirada"}
}

// Consultar (GET /ordens/{id}?modulo=; sem modulo = KALMAN).
func (m *Motor) Consultar(modulo string, id int64) Resposta {
	var r Resposta
	m.Fazer(func() {
		op := m.operacaoDo(Pedido{Modulo: modulo, OperacaoID: &id})
		if op == nil {
			r = Resposta{"existe": false}
			return
		}
		r = m.descrever(op)
		r["dia"], r["acompanhada"] = op.Data, true // v1.32: da memória da instância
	})
	return r
}

// Eventos (GET /eventos?modulo=; sem modulo = todos).
func (m *Motor) Eventos(desde int64, limite int, modulo string) ([]repo.Publicado, error) {
	return m.repo.Publicados(desde, limite, modulo)
}

// ---------------------------------------------------------------- pnt.Ouvinte (só enfileira)

func (m *Motor) Logou() {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	m.entrarFIX(m.aoLogar)
}
func (m *Motor) Caiu() {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	m.entrarFIX(func() {
		m.conciliando = false
		m.registrarQueda(dominio.ConectorPnT, "a sessão FIX caiu")
		m.al.Emitir("SESSAO_CAIU", "", "sessão FIX caiu", 0)
	})
}
func (m *Motor) Recebeu(msg pnt.Mensagem) {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	metricas.FixMensagens.Inc("recebida", msg.Tipo)
	m.marcarChegada(msg.Texto(11), msg.Texto(41))
	if (msg.Tipo == "8" && msg.Texto(150) == "I") || msg.Tipo == "j" {
		// resposta de mass status chegou (ainda que na fila): o silêncio da conciliação conta daqui
		m.chegadaMass.Store(m.rel.Agora().UnixNano())
	}
	m.entrarFIX(func() { m.processadas++; m.processar(msg) })
}
func (m *Motor) RejeicaoRecebida(msg pnt.Mensagem) {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	metricas.FixMensagens.Inc("recebida", "3")
	m.entrarFIX(func() { m.rejeicaoSessao(msg) })
}
func (m *Motor) MensagemIlegivel(texto string) {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	m.entrarFIX(func() { m.processadas++; m.mensagemIlegivel(texto) })
}
func (m *Motor) RejeicaoEnviada(msg pnt.Mensagem) {
	if m.p.PnTDesligado {
		return // PNT_DESLIGADO: nenhuma sessão FIX vale
	}
	m.entrarFIX(func() { m.processadas++; m.rejeicaoEnviada(msg) })
}
func (m *Motor) LogonRecusado(texto string) {
	if m.p.PnTDesligado {
		return
	}
	m.entrarFIX(func() { m.logonRecusado(texto) })
}
func (m *Motor) EventoSessao(tipo, texto string) {
	if m.p.PnTDesligado {
		return
	}
	m.entrarFIX(func() { m.registrarSessao(tipo, texto, origemPnT) })
}
func (m *Motor) StoreIlegivel(texto string) {
	if m.p.PnTDesligado {
		return
	}
	m.entrarFIX(func() { m.storeIlegivel(texto) })
}

// ---------------------------------------------------------------- carga do dia

func (m *Motor) carregarDia() error {
	m.dia = m.hoje()
	m.ops, m.porOp = nil, map[chaveOperacao]*operacao{}
	m.porClOrd, m.por37, m.donoDa, m.clordPorSeq = map[string]*ordem{}, map[string]*ordem{}, map[*ordem]*operacao{}, map[int]string{}
	ops, ords, err := m.repo.CarregarDia(m.dia)
	if err != nil {
		return err
	}
	for i := range ops {
		if m.p.Amb.Legado == "" && dominio.AmbienteDe(ops[i].Ambiente) != m.amb {
			continue // v1.26: a operação do outro ambiente é da outra instância
		}
		// na equivalência ORDENS_AMBIENTE a instância é uma só e carrega tudo (no PRODUCAO, as
		// operações gravadas antes da 0014 são SIMULADOR e a posição delas não pode ficar órfã)
		op := &operacao{Operacao: ops[i], persistida: true, gravada: ops[i].Copia()}
		m.aoVivo.Associar(op.Modulo, op.OperacaoID, op.UID)
		m.ops = append(m.ops, op)
		m.porOp[chaveOperacao{op.Modulo, op.OperacaoID}] = op
		m.donos.Store(chaveOperacao{op.Modulo, op.OperacaoID}, m.amb)
		if op.Estado == dominio.PosicionadaSemProtecao {
			op.semProtecaoDesde = m.agora()
		}
	}
	for i := range ords {
		op := m.porOp[chaveOperacao{ords[i].Modulo, ords[i].OperacaoID}]
		if op == nil {
			continue
		}
		o := &ordem{Ordem: ords[i], enviada: ords[i].CriadaEm, persistida: true, gravada: ords[i]}
		m.indexar(op, o)
	}
	m.recontarReplaces()
	if v, ok, _ := m.repo.LerEstado(m.chaveEstado("parada")); ok && v != "" {
		var p Parada
		if json.Unmarshal([]byte(v), &p) == nil {
			m.parada = &p
		}
	}
	if v, ok, _ := m.repo.LerEstado(m.chaveEstado("zeragem_feita")); ok && v == m.dia {
		m.zeragemFeita = true
	}
	m.entradasHoje = map[string]int{}
	for _, op := range m.ops {
		m.entradasHoje[op.Modulo]++
	}
	umMinuto := m.agora().Add(-time.Minute)
	for _, op := range m.ops {
		if op.CriadaEm.After(m.ultimaEntrada) {
			m.ultimaEntrada = op.CriadaEm
		}
		if op.CriadaEm.After(umMinuto) {
			m.entradasRec = append(m.entradasRec, op.CriadaEm)
		}
		if op.Divergente && !op.Estado.Final() {
			m.divergente = true
		}
	}
	sort.Slice(m.entradasRec, func(i, j int) bool { return m.entradasRec[i].Before(m.entradasRec[j]) })
	m.entradasUID, m.ultimaEntradaUID, m.ultimaOpUID = map[int][]time.Time{}, map[ladoUID]time.Time{}, map[int]*operacao{}
	ordenadas := append([]*operacao(nil), m.ops...)
	sort.SliceStable(ordenadas, func(i, j int) bool { return ordenadas[i].CriadaEm.Before(ordenadas[j].CriadaEm) })
	for _, op := range ordenadas {
		m.registrarEntradaUID(op)
	}
	if n, err := m.repo.EnviosDesde(umMinuto, m.amb); err == nil {
		for i := 0; i < n; i++ {
			m.enviosRec = append(m.enviosRec, m.agora())
		}
	}
	m.versaoFills++
	// v1.10 B: o motor atribui os IDs e deduplica os fills em memória
	maxOp, maxOrdem, err := m.repo.MaioresIDs()
	if err != nil {
		return err
	}
	m.ids.subir(maxOp, maxOrdem)
	de, err := time.ParseInLocation("2006-01-02", m.dia, relogio.Fuso)
	if err != nil {
		return err
	}
	if m.execVistos, err = m.repo.ChavesFillDoDia(de, de.AddDate(0, 0, 1), m.amb); err != nil {
		return err
	}
	slog.Info("dia carregado", "dia", m.dia, "operacoes", len(m.ops), "posicao", m.posicaoTotal(), "parada", m.parada, "fills_vistos", len(m.execVistos))
	return nil
}

func (m *Motor) indexar(op *operacao, o *ordem) {
	achou := false
	for _, x := range op.ordens {
		if x == o {
			achou = true
		}
	}
	if !achou {
		op.ordens = append(op.ordens, o)
	}
	m.donoDa[o] = op
	m.porClOrd[o.ClOrdBase] = o
	m.porClOrd[o.ClOrdAtual] = o
	if o.OrderID != "" {
		m.por37[o.OrderID] = o
	}
}

func (m *Motor) localizar(id37, cl, orig string) *ordem {
	if id37 != "" && id37 != "NONE" {
		if o := m.por37[id37]; o != nil {
			return o
		}
	}
	if o := m.porClOrd[cl]; cl != "" && o != nil {
		return o
	}
	if o := m.porClOrd[orig]; orig != "" && o != nil {
		return o
	}
	return nil
}

// ---------------------------------------------------------------- persistência e publicação

// salvarOp / salvarOrdem: entram no lote da volta (gravados no commit, só se mudaram).
func (m *Motor) salvarOp(op *operacao) { m.v.opsSujas[op] = true }

func (m *Motor) salvarOrdem(o *ordem) { m.v.ordensSujas[o] = true }

// gravarEstado: kalmanordemestado, no lote da volta.
func (m *Motor) gravarEstado(k, v string) {
	m.v.estados = append(m.v.estados, repo.EstadoNovo{Chave: m.chaveEstado(k), Valor: v, Em: m.agora()})
}

// chaveEstado (v1.26): o estado gravado (parada, zeragem, contador de sinais) é da instância; o do
// REAL leva o prefixo "REAL:" (fora da equivalência), e o do SIMULADOR fica com as chaves de antes.
func (m *Motor) chaveEstado(k string) string {
	if m.amb == dominio.AmbienteReal && m.p.Amb.Legado == "" {
		return "REAL:" + k
	}
	return k
}

func (m *Motor) mudar(op *operacao, e dominio.EstadoOperacao) {
	if op.Estado == e {
		return
	}
	slog.Info("operação", "op", op.OperacaoID, "de", op.Estado, "para", e)
	op.Estado = e
	m.salvarOp(op)
}

func (m *Motor) publicar(tipo string, op *operacao, dados map[string]any) {
	d := map[string]any{}
	var id int64
	mod := ""
	if op != nil {
		id, mod = op.OperacaoID, op.Modulo
		d["modulo"] = op.Modulo
		d["operacao_id"] = op.OperacaoID
		d["uid"] = op.UID
		d["ambiente"] = dominio.AmbienteDe(op.Ambiente)
	} else {
		d["ambiente"] = m.amb // v1.26: o evento sem operação (parada, alerta) é da instância
	}
	for k, v := range dados {
		if t, ok := v.(string); ok {
			v = alerta.ASCII(t) // v1.4 L1
		}
		d[k] = v
	}
	b, err := json.Marshal(d)
	if err != nil {
		slog.Error("publicar", "tipo", tipo, "erro", err)
		return
	}
	m.v.publicados = append(m.v.publicados, repo.PublicadoNovo{Tipo: tipo, Modulo: mod, OperacaoID: id, Dados: b, Em: m.agora()})
	slog.Info("evento", "tipo", tipo, "dados", string(b))
}

// publicarAlerta: o alerta só traz o operacao_id; o módulo é o da operação do dia com esse id
// (com o mesmo id em dois módulos, o primeiro — alerta com módulo próprio é da v2).
func (m *Motor) publicarAlerta(codigo, texto string, op int64, o alerta.Origem) {
	d := map[string]any{"codigo": codigo, "texto": texto}
	mod := ""
	if op != 0 {
		d["operacao_id"] = op
		for _, x := range m.ops {
			if x.OperacaoID == op {
				mod = x.Modulo
				d["modulo"] = mod
				break
			}
		}
	}
	b, _ := json.Marshal(d)
	m.v.publicados = append(m.v.publicados, repo.PublicadoNovo{Tipo: "ALERTA", Modulo: mod, OperacaoID: op, Dados: b, Em: m.agora()})
	if op == 0 {
		// alerta sem operação: também no registro da sessão (v1.5 R3)
		tipo := "ALERTA"
		if codigo == "CONCILIACAO" {
			tipo = "CONCILIACAO"
		}
		if o.Conector == "" {
			o.Conector = ConectorDoAlerta(codigo, texto)
		}
		m.registrarSessao(tipo, codigo+": "+texto, o)
	}
}

// registrarSessao (v1.5 R3): GET /sessao/eventos. Texto em ASCII (v1.4 L1). v1.34: com o conector e o
// canal de quem emitiu; o ambiente é o da instância (montarLote).
func (m *Motor) registrarSessao(tipo, texto string, o alerta.Origem) {
	m.v.sessao = append(m.v.sessao, repo.EventoSessao{Tipo: tipo, Texto: alerta.ASCII(texto), Em: m.agora(), Conector: o.Conector, Canal: o.Canal})
}

// Os conectores do registro da sessão (v1.34, SPEC-ADMIN-CONECTORES-v1 §3): SERVICO é o que não é de
// conector (conciliação, limites, configuração, parada).
const ConectorServico = "SERVICO"

var (
	origemPnT    = alerta.Origem{Conector: dominio.ConectorPnT}
	alertasDoPnT = map[string]bool{"SESSAO_CAIU": true, "SESSAO_VOLTOU": true, "SESSAO_REJEITOU_MENSAGEM": true, "MENSAGEM_ILEGIVEL": true,
		"SESSAO_PRESA_NO_PNT": true, "FIX_STORE_ILEGIVEL": true, "MASS_STATUS_REJEITADO": true, "RECUSA_PNT": true,
		"PNT_BOLSA_INDISPONIVEL": true, "PENDENTE_39A": true}
)

// ConectorDoAlerta: o conector de um alerta emitido sem origem, pelo código (o RESOLVIDO, pelo código
// que ele resolve: "CODIGO" ou "CODIGO: chave"). Os da ponte Flexscan saem com a origem (OuvinteFlexscan).
func ConectorDoAlerta(codigo, texto string) string {
	if codigo == "RESOLVIDO" {
		codigo, _, _ = strings.Cut(texto, ":")
	}
	switch {
	case alertasDoPnT[codigo]:
		return dominio.ConectorPnT
	case strings.HasPrefix(codigo, "FLEXSCAN_"), codigo == "RECUSA_FLEXSCAN":
		return dominio.ConectorFlexscan
	}
	return ConectorServico
}

// ---------------------------------------------------------------- utilitários

func (m *Motor) agora() time.Time { return m.rel.Agora() }
func (m *Motor) hoje() string     { return m.agora().In(relogio.Fuso).Format("2006-01-02") }

func (m *Motor) horaDoDia() time.Duration {
	t := m.agora().In(relogio.Fuso)
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
}

func (m *Motor) posicaoTotal() int {
	s := 0
	for _, op := range m.ops {
		s += op.posicao()
	}
	return s
}

// precoDia: o preco do resultado do dia por conector (índice idxConector): cada conector com a
// sua fonte (SPEC-FLEXSCAN-v1).
type precoDia [2]*decimal.Decimal

func idxConector(con string) int {
	if con == dominio.ConectorFlexscan {
		return 1
	}
	return 0
}

var conectores = [2]string{dominio.ConectorPnT, dominio.ConectorFlexscan}

// precoDoDia: o preco para o resultado do dia (Parte 5) — o do vigente, fresco, de cada conector, e
// só se nenhuma posição aberta estiver em outro contrato (pendência 2 da v1.1: suspenso durante a
// divergência). l é a leitura da fonte do PnT (a de sempre); a da Flexscan, se própria, é lida aqui.
// ok=false: falta o preço do PnT (como antes) ou o de um conector com posição aberta.
func (m *Motor) precoDoDia(l preco.Leitura) (precoDia, bool) {
	var px precoDia
	for _, op := range m.ops {
		if !op.Estado.Final() && op.posicao() != 0 && m.divergenteOp(op) {
			return px, false
		}
	}
	px[0] = m.precoConfiavel(l, m.vigente)
	if m.precosFlx != nil {
		px[1] = m.precoConfiavel(m.precosFlx.Ler(), m.vigenteFlx)
	} else {
		px[1] = px[0]
	}
	if px[0] == nil {
		return px, false
	}
	a := m.agregadoAtual()
	for i := range px {
		if px[i] == nil && a.somaPos[i] != 0 {
			return px, false
		}
	}
	return px, true
}

// resultadoDoDia: realizado + aberto de todas as operações. O aberto é Σ (último − médio) × posição
// = último × Σposição − Σ(médio × posição): os agregados só são recalculados quando um fill muda
// algo (versaoFills), e a conta por entrada fica O(1) — antes, O(operações do dia) em decimal a cada
// entrada (v1.10: 40% da CPU do motor numa rajada de 1.000).
func (m *Motor) resultadoDoDia(ultimo precoDia) decimal.Decimal {
	a := m.agregadoAtual()
	r := a.realizado
	for i := range ultimo {
		if ultimo[i] != nil {
			r = r.Add(ultimo[i].Mul(decimal.NewFromInt(a.somaPos[i])).Sub(a.somaMedioPos[i]))
		}
	}
	return r
}

// agregadoAtual: os agregados do dia, recalculados só se um fill mudou algo.
func (m *Motor) agregadoAtual() *agregadoDia {
	a := &m.agregado
	if !a.valido || a.versao != m.versaoFills {
		a.realizado, a.somaPos, a.somaMedioPos = decimal.Zero, [2]int64{}, [2]decimal.Decimal{decimal.Zero, decimal.Zero}
		for _, op := range m.ops {
			m.somarContribuicao(op, 1)
		}
		a.versao, a.valido = m.versaoFills, true
	}
	return a
}

// somarContribuicao: soma (sinal 1) ou tira (sinal -1) a parte da operação nos agregados; o fill
// tira antes de mudar a ordem e soma depois (aplicarFill), sem recalcular o dia.
func (m *Motor) somarContribuicao(op *operacao, sinal int64) {
	a := &m.agregado
	s := decimal.NewFromInt(sinal)
	a.realizado = a.realizado.Add(op.pnlRealizado().Mul(s))
	pos := op.posicao()
	if pe, ok := op.medio(true); pos != 0 && ok {
		i := idxConector(op.conector())
		a.somaPos[i] += sinal * int64(pos)
		a.somaMedioPos[i] = a.somaMedioPos[i].Add(pe.Mul(decimal.NewFromInt(sinal * int64(pos))))
	}
}

// agregadoDia: os agregados de resultadoDoDia; a parte aberta, por conector (cada um com o seu
// preço).
type agregadoDia struct {
	valido       bool
	versao       int64
	realizado    decimal.Decimal
	somaPos      [2]int64
	somaMedioPos [2]decimal.Decimal
}

// arredondamento ao tick
func (m *Motor) acima(p decimal.Decimal) int64 {
	t := decimal.NewFromInt(m.p.Tick)
	return p.Div(t).Ceil().Mul(t).IntPart()
}

func (m *Motor) abaixo(p decimal.Decimal) int64 {
	t := decimal.NewFromInt(m.p.Tick)
	return p.Div(t).Floor().Mul(t).IntPart()
}

func (m *Motor) agressivo(l dominio.Lado, p decimal.Decimal) int64 {
	if l == dominio.Compra {
		return m.acima(p)
	}
	return m.abaixo(p)
}

func aparar(ts []time.Time, limite time.Time) []time.Time {
	i := 0
	for i < len(ts) && ts[i].Before(limite) {
		i++
	}
	return ts[i:]
}

func chaveOp(prefixo string, op *operacao) string {
	if op.Modulo != dominio.ModuloPadrao {
		return prefixo + ":" + op.Modulo + ":" + strconv.FormatInt(op.OperacaoID, 10)
	}
	return prefixo + ":" + strconv.FormatInt(op.OperacaoID, 10)
}

type recusa struct {
	codigo, motivo string
	porLimite      bool
	causa          string // v1.36: o porquê do REAL_CADASTRO_INUTILIZAVEL (o campo `causa` da resposta)
}

func simples(c, m string) *recusa { return &recusa{codigo: c, motivo: m} }
func limite(c, m string) *recusa  { return &recusa{codigo: c, motivo: m, porLimite: true} }

// TrafegoFlexscan (GET /flexscan/trafego, v1.21 §1): o tráfego da ponte, com a operação, o módulo e o
// uid de cada linha pelo clordid (o mapa do monitor ao vivo; sem a fila do motor). ok falso = sem o
// conector Flexscan.
// v1.30: a ponte da corretora (?corretora=, no modo por corretora); erro = corretora inválida (400).
func (m *Motor) TrafegoFlexscan(corretora string, desde int64, limite int) (map[string]any, bool, error) {
	c, err := m.canalTrafego(corretora)
	if c == nil {
		return nil, err != nil, err
	}
	t, ok := c.e.(interface {
		Trafego(int64, int) ([]flexscan.LinhaTrafego, int64, map[string]any)
	})
	if !ok {
		return nil, false, nil
	}
	ls, ult, saude := t.Trafego(desde, limite)
	preencherOperacao(ls, m.aoVivo.Dono)
	r := map[string]any{"mensagens": ls, "ultimo_seq": ult, "saude": saude}
	if m.porCorretora() {
		r["corretora"] = c.nome
	}
	return r, true, nil
}

// preencherOperacao: a operação e o módulo de cada linha, pelo ClOrdID (ou pelos retratos de um
// webhook, se todos forem da mesma operação), e o dono pela função dada.
func preencherOperacao(ls []flexscan.LinhaTrafego, dono func(string, int64) (int, bool)) {
	for i := range ls {
		var mod string
		var op int64
		var achou bool
		if ls[i].ClOrdID != nil {
			mod, _, op, achou = doClOrdID(*ls[i].ClOrdID)
		} else {
			mod, op, achou = mesmaOperacao(ls[i].ClOrdIDs)
		}
		if !achou {
			continue
		}
		ls[i].OperacaoID, ls[i].Modulo = &op, &mod
		if uid, ok := dono(mod, op); ok {
			ls[i].UID = &uid
		}
	}
}

// LimiteEventosDiaFlexscan (v1.23): teto de eventos lidos para o tráfego de um dia (um pregão cheio
// fica perto de 1.500); acima dele, as linhas mais recentes e "cortado": true.
const LimiteEventosDiaFlexscan = 50000

// TrafegoFlexscanDoDia (v1.23): o tráfego de um dia inteiro, do kalmanordemevento (o mesmo
// LinhasDoRegistro da recarga na partida), para a aba "Flexscan ao vivo" ver ontem e datas passadas
// — o buffer em memória só guarda as últimas 2.000 linhas desde a partida. As consultas que não
// mudaram o estado nunca foram gravadas e não aparecem. seq = a ordem no dia (1..N); o dono vem das
// operações do dia. ok=false: sem a Flexscan (404, como o ao vivo).
func (m *Motor) TrafegoFlexscanDoDia(corretora, dia string) (map[string]any, bool, error) {
	c, err := m.canalTrafego(corretora)
	if c == nil {
		return nil, err != nil, err
	}
	r, err := trafegoDoDia(m.repo, m.amb, c.nome, dia)
	return r, true, err
}

// mesmaOperacao (v1.21.1): a operação de um webhook com vários retratos, se todos forem dela.
func mesmaOperacao(cls []string) (modulo string, op int64, ok bool) {
	for i, cl := range cls {
		m, _, o, achou := doClOrdID(cl)
		if !achou || (i > 0 && (m != modulo || o != op)) {
			return "", 0, false
		}
		modulo, op = m, o
	}
	return modulo, op, len(cls) > 0
}

// corretora (28/10): o nome do conector da operação nos textos de alerta e recusa ("PnT" ou
// "Flexscan"); a operação da Flexscan não aparece mais como do PnT.
func (op *operacao) corretora() string {
	if op.conector() == dominio.ConectorFlexscan {
		return "Flexscan"
	}
	return "PnT"
}

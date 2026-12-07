package flexscan

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"gammaquant.com.br/kalman-ordens/internal/config"
	"gammaquant.com.br/kalman-ordens/internal/relogio"
)

// Assinatura HMAC dos webhooks (docs/referencia/flexscan-webhook-signature.md; aprovada em 26/11).
// A Flexscan gera o secret a cada POST /webhooks (64 hex) e o devolve só na resposta; a rotação é
// o POST /webhooks/{id}/secret (mesmo id, o anterior deixa de valer na hora). O secret fica só aqui,
// na memória da ponte: nunca em log, configuração, tráfego, banco, alerta, /saude ou /metrics. O
// notifier assina com X-Iflex-Timestamp e X-Iflex-Signature = "v1=" + hex(HMAC_SHA256(secret,
// ts + "." + corpo bruto)). Do X-Iflex-Webhook-Id nada depende (a API diz que ele "não existe").
//
// FLEXSCAN_WEBHOOK_ASSINATURA:
//   - desligada (o padrão): como antes — o secret não é guardado, nada é conferido nem rotacionado;
//   - observa: guarda e rotaciona o secret, confere e conta cada webhook, mas aceita todos (200);
//   - exige: só a assinatura válida passa; a inválida é descartada com 401 (a consulta cobre).
//
// Os avisos (George, 30/11): no journal, um WARN por dia e classe, nos dois modos; no Telegram
// (FLEXSCAN_WEBHOOK_ASSINATURA, não crítico), só a recusa do exige, no máximo um por AvisoRecusaCada,
// com as recusas contadas desde o anterior. Em observa, nada vai ao Telegram.

const (
	AssinaturaDesligada = "desligada"
	AssinaturaObserva   = "observa"
	AssinaturaExige     = "exige"
)

// As classes de cada webhook conferido (o contador do /saude e o resumo do tráfego).
const (
	assValida         = "valida"
	assValidaAnterior = "valida_anterior" // com o secret de antes da rotação, nos 2 min
	assSemHeaders     = "sem_headers"     // nem X-Iflex-Timestamp nem X-Iflex-Signature
	assIncompleta     = "incompleta"      // só um dos dois
	assPrefixo        = "prefixo"         // sem o "v1="
	assTimestamp      = "timestamp"       // ilegível ou fora de ±ToleranciaAssinatura
	assSemSegredo     = "sem_segredo"     // a ponte não conhece nenhum secret (rotação falhou?)
	assInvalida       = "assinatura"      // nenhum secret conhecido dá esta assinatura
)

// classesAssinatura: todas, na ordem (a contagem do /saude tem sempre as mesmas chaves).
var classesAssinatura = []string{assValida, assValidaAnterior, assSemHeaders, assIncompleta, assPrefixo, assTimestamp, assSemSegredo, assInvalida}

// ToleranciaAssinatura: a janela do X-Iflex-Timestamp (a sugestão da Flexscan, 5 min).
const ToleranciaAssinatura = 5 * time.Minute

// AnteriorValePor: o secret de antes de uma rotação ainda é aceito (o webhook já em voo).
const AnteriorValePor = 2 * time.Minute

// AvisoRecusaCada: o intervalo mínimo entre dois avisos de recusa no Telegram (modo exige).
const AvisoRecusaCada = time.Hour

// ModoAssinatura lê FLEXSCAN_WEBHOOK_ASSINATURA (vazio = desligada).
func ModoAssinatura(v string) (string, error) {
	switch m := strings.ToLower(strings.TrimSpace(v)); m {
	case "", AssinaturaDesligada:
		return AssinaturaDesligada, nil
	case AssinaturaObserva, AssinaturaExige:
		return m, nil
	}
	return "", fmt.Errorf("FLEXSCAN_WEBHOOK_ASSINATURA %q: desligada, observa ou exige", v)
}

// ConferirConfig: o que a partida recusa na configuração de uma ponte (a agenda e o modo).
func ConferirConfig(c config.Config) error {
	if _, err := AgendaDe(c); err != nil {
		return err
	}
	_, err := ModoAssinatura(c.Texto("FLEXSCAN_WEBHOOK_ASSINATURA", ""))
	return err
}

type segredoAnterior struct {
	valor []byte
	ate   time.Time
}

// estadoAssinatura (sob p.mu): os secrets vigentes por id de cadastro, os anteriores ainda aceitos e
// os contadores. Nenhum valor sai daqui.
type estadoAssinatura struct {
	atuais     map[string][]byte
	anteriores []segredoAnterior
	obtidoEm   time.Time
	contagem   map[string]int64
	rotacoes   int64
	rotFalhas  int64
	ultima     string
	ultHeaders string
	ultEm      time.Time
	avisado    map[string]string // classe → o dia do WARN no journal (um por dia e classe)
	avisoRecEm time.Time         // o último aviso de recusa no Telegram (exige)
	recusasAv  int64             // as recusas desde o último aviso no Telegram (com a que avisa)
}

func (p *Ponte) assinaturaLigada() bool { return p.cfg.Assinatura != AssinaturaDesligada }

// guardarSegredoLocked: o secret de um cadastro (resposta do POST ou da rotação). O que havia para o
// mesmo id vira o anterior, aceito por AnteriorValePor.
func (p *Ponte) guardarSegredoLocked(id, segredo string, agora time.Time) {
	a := &p.assin
	if a.atuais == nil {
		a.atuais = map[string][]byte{}
	}
	if v, ok := a.atuais[id]; ok {
		a.anteriores = append(a.anteriores, segredoAnterior{valor: v, ate: agora.Add(AnteriorValePor)})
	}
	a.atuais[id] = []byte(segredo)
	a.obtidoEm = agora
}

// esquecerCadastrosLocked: os ids que o GET não mostra mais (a limpeza da madrugada) saem.
func (p *Ponte) esquecerCadastrosLocked(presentes []string) {
	for id := range p.assin.atuais {
		if !slices.Contains(presentes, id) {
			delete(p.assin.atuais, id)
		}
	}
}

// semSegredoLocked: os ids dos nossos cadastros cujo secret a ponte não conhece (depois de um
// restart, ou de um cadastro feito por fora): esses são rotacionados.
func (p *Ponte) semSegredoLocked(ids []string) []string {
	var r []string
	for _, id := range ids {
		if _, ok := p.assin.atuais[id]; !ok {
			r = append(r, id)
		}
	}
	return r
}

// nomesIflex: só os NOMES dos headers X-Iflex-* recebidos, em ordem, nunca os valores.
func nomesIflex(h http.Header) string {
	var ns []string
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), "x-iflex-") {
			ns = append(ns, http.CanonicalHeaderKey(k))
		}
	}
	slices.Sort(ns)
	return strings.Join(ns, ",")
}

// ConferirAssinatura: a classe do webhook e se ele passa (o receptor chama, antes do parse). Com a
// assinatura desligada, classe vazia e passa, sem tocar em nada.
func (p *Ponte) ConferirAssinatura(h http.Header, corpo []byte) (classe, headers string, passa bool) {
	if !p.assinaturaLigada() {
		return "", "", true
	}
	agora := p.rel.Agora()
	headers = nomesIflex(h)
	ts, sig := h.Get("X-Iflex-Timestamp"), h.Get("X-Iflex-Signature")
	p.mu.Lock()
	classe = p.classificarLocked(ts, sig, corpo, agora)
	a := &p.assin
	if a.contagem == nil {
		a.contagem = map[string]int64{}
	}
	a.contagem[classe]++
	a.ultima, a.ultHeaders, a.ultEm = classe, headers, agora
	passa = p.cfg.Assinatura == AssinaturaObserva || classe == assValida || classe == assValidaAnterior
	journal, telegram, recusas := false, false, int64(0)
	if classe != assValida && classe != assValidaAnterior {
		if a.avisado == nil {
			a.avisado = map[string]string{}
		}
		if dia := diaDe(agora); a.avisado[classe] != dia {
			a.avisado[classe], journal = dia, true
		}
	}
	if !passa {
		a.recusasAv++
		if a.avisoRecEm.IsZero() || !agora.Before(a.avisoRecEm.Add(AvisoRecusaCada)) {
			telegram, recusas = true, a.recusasAv
			a.avisoRecEm, a.recusasAv = agora, 0
		}
	}
	p.mu.Unlock()
	nomes := headers
	if nomes == "" {
		nomes = "nenhum"
	}
	if journal {
		efeito := "aceito (modo observa)"
		if !passa {
			efeito = "descartado com 401 (modo exige; a consulta cobre)"
		}
		slog.Warn("flexscan: webhook com assinatura não válida, primeiro do dia nesta classe", "classe", classe,
			"headers", nomes, "modo", p.cfg.Assinatura, "efeito", efeito)
	}
	if telegram {
		p.ouv.Alertar("FLEXSCAN_WEBHOOK_ASSINATURA", "", fmt.Sprintf("[flexscan] webhook com assinatura %s (headers X-Iflex: %s): descartado com 401 (modo exige; a consulta cobre); %d recusa(s) desde o aviso anterior; o próximo aviso, no mínimo em 1 h",
			textoClasse(classe), nomes, recusas))
	}
	return classe, headers, passa
}

func textoClasse(c string) string {
	switch c {
	case assSemHeaders:
		return "ausente (sem os headers)"
	case assIncompleta:
		return "incompleta (falta X-Iflex-Timestamp ou X-Iflex-Signature)"
	case assPrefixo:
		return "sem o prefixo v1="
	case assTimestamp:
		return "com o timestamp fora de 5 min ou ilegivel"
	case assSemSegredo:
		return "nao conferida (a ponte nao conhece o secret do cadastro)"
	case assInvalida:
		return "invalida (nao bate com o secret do cadastro)"
	}
	return c
}

func (p *Ponte) classificarLocked(ts, sig string, corpo []byte, agora time.Time) string {
	switch {
	case ts == "" && sig == "":
		return assSemHeaders
	case ts == "" || sig == "":
		return assIncompleta
	case !strings.HasPrefix(sig, "v1="):
		return assPrefixo
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return assTimestamp
	}
	if d := agora.Sub(time.Unix(n, 0)); d > ToleranciaAssinatura || d < -ToleranciaAssinatura {
		return assTimestamp
	}
	a := &p.assin
	vivos := a.anteriores[:0]
	for _, x := range a.anteriores {
		if agora.Before(x.ate) {
			vivos = append(vivos, x)
		}
	}
	a.anteriores = vivos
	if len(a.atuais) == 0 && len(a.anteriores) == 0 {
		return assSemSegredo
	}
	recebida, err := hex.DecodeString(sig[len("v1="):])
	if err != nil {
		return assInvalida
	}
	for _, v := range a.atuais {
		if hmac.Equal(recebida, assinar(v, ts, corpo)) {
			return assValida
		}
	}
	for _, x := range a.anteriores {
		if hmac.Equal(recebida, assinar(x.valor, ts, corpo)) {
			return assValidaAnterior
		}
	}
	return assInvalida
}

// assinar: HMAC_SHA256(secret, ts + "." + corpo bruto).
func assinar(segredo []byte, ts string, corpo []byte) []byte {
	m := hmac.New(sha256.New, segredo)
	m.Write([]byte(ts))
	m.Write([]byte{'.'})
	m.Write(corpo)
	return m.Sum(nil)
}

// saudeAssinaturaLocked: o bloco webhook_assinatura do /saude (sem nenhum valor de secret). As
// mesmas chaves em todos os modos (o contrato do /saude); desligada = zeros e null.
func (p *Ponte) saudeAssinaturaLocked() map[string]any {
	a := &p.assin
	var obtido, ultEm any
	if !a.obtidoEm.IsZero() {
		obtido = a.obtidoEm.In(relogio.Fuso).Format(time.RFC3339)
	}
	if !a.ultEm.IsZero() {
		ultEm = a.ultEm.In(relogio.Fuso).Format(time.RFC3339)
	}
	cont := map[string]int64{}
	for _, k := range classesAssinatura {
		cont[k] = a.contagem[k]
	}
	return map[string]any{"modo": p.cfg.Assinatura, "segredos_conhecidos": len(a.atuais), "segredo_obtido_em": obtido,
		"contagem": cont, "rotacoes": a.rotacoes, "rotacoes_falhas": a.rotFalhas,
		"ultima": nulo(a.ultima), "ultimos_headers": nulo(a.ultHeaders), "ultima_em": ultEm}
}

package flexscan

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gammaquant.com.br/kalman-ordens/internal/flexscan/falso"
	"gammaquant.com.br/kalman-ordens/internal/relogio"
)

const segredoCaminhoTeste = "segredo-do-caminho-0123456789abcdefghijkl"
const urlWebhookTeste = "https://kalman.exemplo/flexscan/webhook/" + segredoCaminhoTeste

// montarAssinatura: a falsa, a ponte no modo dado (logada e com a conferência do cadastro feita) e o
// receptor. antes roda na falsa antes de a ponte subir (o cadastro que já existia, uma falha).
func montarAssinatura(t *testing.T, modo string, antes func(*falso.Falso)) (*falso.Falso, *Ponte, *Receptor, *ouvinteTeste, *relogio.Controlado) {
	t.Helper()
	rel := relogio.NovoControlado(time.Date(2026, 11, 27, 10, 0, 0, 0, relogio.Fuso))
	f := falso.Novo("flx_hmac", "senha-hmac", rel.Agora)
	t.Cleanup(f.Parar)
	if antes != nil {
		antes(f)
	}
	ouv := &ouvinteTeste{}
	p := Nova(Config{URL: f.URL(), Usuario: "flx_hmac", Senha: "senha-hmac", Timeout: time.Second, Webhook: true,
		WebhookURL: urlWebhookTeste, LoginMax: 1000, Assinatura: modo}, ouv, rel)
	p.Iniciar()
	t.Cleanup(p.Parar)
	esperar(t, p.Logado)
	p.Tick()
	esperar(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.fila) == 0 && p.emCurso == 0 && !p.logando && !p.conferindoWebhook && p.webhookCad != nil
	})
	rec, err := NovoReceptor(p, "/flexscan/webhook/", segredoCaminhoTeste)
	if err != nil {
		t.Fatal(err)
	}
	return f, p, rec, ouv, rel
}

// entregar: o webhook com o corpo, assinado como a falsa estiver (flx_assinatura).
func entregar(f *falso.Falso, rec *Receptor, corpo []byte) int {
	req := httptest.NewRequest(http.MethodPost, "/flexscan/webhook/"+segredoCaminhoTeste, bytes.NewReader(corpo))
	for k, v := range f.CabecalhosWebhook(corpo) {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	rec.ServeHTTP(w, req)
	return w.Code
}

func alertasAssinatura(ouv *ouvinteTeste) []string {
	ouv.mu.Lock()
	defer ouv.mu.Unlock()
	var r []string
	for _, a := range ouv.alertas {
		if strings.HasPrefix(a, "FLEXSCAN_WEBHOOK_ASSINATURA ") {
			r = append(r, a)
		}
	}
	return r
}

func blocoAssinatura(p *Ponte) map[string]any {
	return p.Saude()["webhook_assinatura"].(map[string]any)
}

func contagemAssinatura(p *Ponte) map[string]int64 {
	return blocoAssinatura(p)["contagem"].(map[string]int64)
}

// Aprovada em 26/11: o restart com o cadastro presente rotaciona o secret no mesmo id (sem cadastro
// duplicado); em observa, todo webhook passa, com a classe no tráfego e no contador; um WARN no
// journal por dia e classe e nada no Telegram (30/11); só os nomes dos X-Iflex-*; o secret nunca
// aparece (tráfego, eventos, alertas, /saude, log).
func TestAssinaturaObservaRotacaoNoRestart(t *testing.T) {
	var log bytes.Buffer
	antigo := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(antigo)

	f, p, rec, ouv, rel := montarAssinatura(t, AssinaturaObserva, func(f *falso.Falso) {
		f.CadastrarWebhook(urlWebhookTeste, "order.all", "algo.changed") // de antes do restart
	})
	if n := len(f.Webhooks()); n != 1 || f.Rotacoes() != 1 {
		t.Fatalf("o restart com o cadastro presente: %d cadastro(s), %d rotação(ões); esperava 1 e 1", n, f.Rotacoes())
	}
	if b := blocoAssinatura(p); b["segredos_conhecidos"] != 1 || b["rotacoes"] != int64(1) || b["modo"] != AssinaturaObserva {
		t.Fatalf("/saude: %v", b)
	}

	corpo := []byte(`[]`)
	casos := []struct{ modo, classe string }{
		{"sim", assValida}, {"nao", assSemHeaders}, {"nao", assSemHeaders}, {"errada", assInvalida},
		{"velha", assTimestamp}, {"v2", assPrefixo}, {"so_ts", assIncompleta},
	}
	for _, c := range casos {
		f.AssinarWebhooks(c.modo)
		if st := entregar(f, rec, corpo); st != http.StatusOK {
			t.Fatalf("observa, %s: %d", c.modo, st)
		}
		if b := blocoAssinatura(p); b["ultima"] != c.classe {
			t.Fatalf("observa, %s: classe %v, esperava %s", c.modo, b["ultima"], c.classe)
		}
	}
	cont := contagemAssinatura(p)
	if cont[assValida] != 1 || cont[assSemHeaders] != 2 || cont[assInvalida] != 1 || cont[assTimestamp] != 1 || cont[assPrefixo] != 1 || cont[assIncompleta] != 1 {
		t.Fatalf("contagem: %v", cont)
	}
	if p.Saude()["webhooks_recebidos"] != int64(len(casos)) {
		t.Fatalf("em observa, todos entram: %v", p.Saude()["webhooks_recebidos"])
	}
	// observa: nada no Telegram; no journal, um WARN por classe no dia (o segundo sem_headers não
	// repete), nenhum para a válida
	if a := alertasAssinatura(ouv); len(a) != 0 {
		t.Fatalf("observa no Telegram: %v", a)
	}
	if n := strings.Count(log.String(), "primeiro do dia nesta classe"); n != 5 ||
		!strings.Contains(log.String(), "headers=nenhum") || !strings.Contains(log.String(), "headers=X-Iflex-Signature,X-Iflex-Timestamp,X-Iflex-Webhook-Id") {
		t.Fatalf("journal: %d WARN(s)\n%s", n, log.String())
	}

	// o webhook já em voo com o secret de antes da rotação do restart: a ponte nunca o conheceu
	// (nada é guardado entre partidas), então é inválido — em exige, 401 e a consulta cobre
	f.AssinarWebhooks("anterior")
	entregar(f, rec, corpo)
	if b := blocoAssinatura(p); b["ultima"] != assInvalida {
		t.Fatalf("o secret de antes do restart: %v", b["ultima"])
	}
	// o anterior conhecido (o mesmo id com um secret novo, com a ponte no ar): aceito por 2 min, com
	// contador próprio; depois, inválido
	p.mu.Lock()
	p.guardarSegredoLocked("wh-1", "secret-novo-do-teste", rel.Agora())
	p.mu.Unlock()
	f.AssinarWebhooks("sim") // a falsa ainda assina com o que a ponte tinha
	entregar(f, rec, corpo)
	if b := blocoAssinatura(p); b["ultima"] != assValidaAnterior {
		t.Fatalf("o anterior nos 2 min: %v", b["ultima"])
	}
	rel.Avancar(AnteriorValePor + time.Second)
	entregar(f, rec, corpo)
	if b := blocoAssinatura(p); b["ultima"] != assInvalida || contagemAssinatura(p)[assValidaAnterior] != 1 {
		t.Fatalf("o anterior depois dos 2 min: %v %v", b["ultima"], contagemAssinatura(p))
	}
	// os ids que sumiram do GET são esquecidos; os conhecidos não rotacionam
	p.rotacionarDesconhecidos(p.ctx, []string{"wh-1"})
	if f.Rotacoes() != 1 {
		t.Fatalf("o id conhecido rotacionou: %d", f.Rotacoes())
	}
	p.rotacionarDesconhecidos(p.ctx, nil)
	if blocoAssinatura(p)["segredos_conhecidos"] != 0 {
		t.Fatalf("o cadastro que sumiu: %v", blocoAssinatura(p))
	}

	// o secret em lugar nenhum
	ls, _, _ := p.Trafego(0, 1000)
	traf, _ := json.Marshal(ls)
	saude, _ := json.Marshal(p.Saude())
	tudo := ouv.tudo() + log.String() + string(traf) + string(saude)
	for _, sg := range f.Segredos() {
		if strings.Contains(tudo, sg) || strings.Contains(tudo, sg[:16]) {
			t.Fatalf("um secret (%d caracteres) apareceu no registro, no tráfego, no /saude ou no log", len(sg))
		}
	}
	if !strings.Contains(string(traf), "rotacao do secret do cadastro wh-1") || !strings.Contains(string(traf), "[assinatura valida; X-Iflex: X-Iflex-Signature,X-Iflex-Timestamp,X-Iflex-Webhook-Id]") {
		t.Fatalf("tráfego sem a rotação ou sem a classe:\n%s", traf)
	}
}

// exige: o recadastro (cadastro ausente) guarda o secret da resposta do POST, sem rotação; a válida
// passa; a que não vale é descartada com 401, sem ser lida, com a linha no tráfego e a recusa contada;
// no Telegram, a recusa no máximo uma vez por hora, com as recusas desde o aviso anterior (30/11).
func TestAssinaturaExige(t *testing.T) {
	f, p, rec, ouv, rel := montarAssinatura(t, AssinaturaExige, nil)
	if f.Rotacoes() != 0 || len(f.Webhooks()) != 1 || blocoAssinatura(p)["segredos_conhecidos"] != 1 {
		t.Fatalf("o recadastro: %d rotação(ões), %d cadastro(s), %v", f.Rotacoes(), len(f.Webhooks()), blocoAssinatura(p))
	}
	corpo := []byte(`[]`)
	if st := entregar(f, rec, corpo); st != http.StatusOK {
		t.Fatalf("exige, válida: %d", st)
	}
	for _, m := range []string{"nao", "errada", "velha"} {
		f.AssinarWebhooks(m)
		if st := entregar(f, rec, corpo); st != http.StatusUnauthorized {
			t.Fatalf("exige, %s: %d", m, st)
		}
	}
	if n := p.Saude()["webhooks_recebidos"]; n != int64(1) {
		t.Fatalf("só a válida entra: %v", n)
	}
	if rec.Recusas()["assinatura"] != 3 {
		t.Fatalf("recusas: %v", rec.Recusas())
	}
	ls, _, _ := p.Trafego(0, 1000)
	n := 0
	for _, l := range ls {
		if strings.HasPrefix(l.Resumo, "descartado (401)") && *l.StatusHTTP == 401 {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("linhas de descarte: %d", n)
	}
	if a := alertasAssinatura(ouv); len(a) != 1 || !strings.Contains(a[0], "descartado com 401") || !strings.Contains(a[0], "1 recusa(s) desde o aviso anterior") {
		t.Fatalf("exige, as 3 recusas na mesma hora: %v", a)
	}
	// 59 min depois, ainda não; com 1 h, o segundo aviso conta as recusas desde o primeiro
	rel.Avancar(59 * time.Minute)
	f.AssinarWebhooks("errada")
	entregar(f, rec, corpo)
	if a := alertasAssinatura(ouv); len(a) != 1 {
		t.Fatalf("exige, antes de 1 h: %v", a)
	}
	rel.Avancar(time.Minute)
	entregar(f, rec, corpo)
	if a := alertasAssinatura(ouv); len(a) != 2 || !strings.Contains(a[1], "4 recusa(s) desde o aviso anterior") {
		t.Fatalf("exige, com 1 h: %v", a)
	}
	// a válida não avisa nem conta
	f.AssinarWebhooks("sim")
	rel.Avancar(2 * time.Hour)
	if st := entregar(f, rec, corpo); st != http.StatusOK || len(alertasAssinatura(ouv)) != 2 {
		t.Fatalf("exige, a válida depois: %d %v", st, alertasAssinatura(ouv))
	}
}

// desligada (o padrão): como antes da v1.37 — sem rotação, sem conferência, sem bloco além do modo.
func TestAssinaturaDesligada(t *testing.T) {
	f, p, rec, _, _ := montarAssinatura(t, "", func(f *falso.Falso) {
		f.CadastrarWebhook(urlWebhookTeste, "order.all", "algo.changed")
	})
	if f.Rotacoes() != 0 {
		t.Fatalf("desligada não rotaciona: %d", f.Rotacoes())
	}
	f.AssinarWebhooks("errada")
	if st := entregar(f, rec, []byte(`[]`)); st != http.StatusOK {
		t.Fatalf("desligada: %d", st)
	}
	if b := blocoAssinatura(p); b["modo"] != AssinaturaDesligada || b["segredos_conhecidos"] != 0 || contagemAssinatura(p)[assValida]+contagemAssinatura(p)[assInvalida] != 0 || b["ultima"] != nil {
		t.Fatalf("/saude desligada: %v", b)
	}
	ls, _, _ := p.Trafego(0, 1000)
	for _, l := range ls {
		if strings.Contains(l.Resumo, "assinatura") || strings.Contains(l.Resumo, "rotacao") {
			t.Fatalf("desligada, tráfego: %s", l.Resumo)
		}
	}
}

// a rotação que falha: contada, o webhook fica sem_segredo (em observa, passa).
func TestAssinaturaRotacaoFalha(t *testing.T) {
	f, p, rec, _, _ := montarAssinatura(t, AssinaturaObserva, func(f *falso.Falso) {
		f.CadastrarWebhook(urlWebhookTeste, "order.all", "algo.changed")
		f.FalharWebhooks("ROTACAO", http.StatusInternalServerError)
	})
	if b := blocoAssinatura(p); b["rotacoes_falhas"] != int64(1) || b["segredos_conhecidos"] != 0 {
		t.Fatalf("/saude: %v", b)
	}
	if st := entregar(f, rec, []byte(`[]`)); st != http.StatusOK || blocoAssinatura(p)["ultima"] != assSemSegredo {
		t.Fatalf("sem secret conhecido: %d %v", st, blocoAssinatura(p)["ultima"])
	}
}

func TestModoAssinatura(t *testing.T) {
	for v, quer := range map[string]string{"": AssinaturaDesligada, "Observa": AssinaturaObserva, " exige ": AssinaturaExige, "desligada": AssinaturaDesligada} {
		if m, err := ModoAssinatura(v); err != nil || m != quer {
			t.Errorf("%q: %q %v", v, m, err)
		}
	}
	if _, err := ModoAssinatura("sim"); err == nil {
		t.Error("valor inválido aceito")
	}
}

package flexscan

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Cadastro do webhook (SPEC-ORDENS v1.21 §2 e v1.21.1, SPEC-FLEXSCAN-v1 §5.4). Na partida e a cada
// ConfereWebhook: GET da lista do usuário; sem a nossa URL com os dois gatilhos (somados entre os
// nossos cadastros), cadastra de novo só os que faltam (sem apagar nem substituir os outros
// cadastros, sem repetir um gatilho já cadastrado) e alerta crítico FLEXSCAN_WEBHOOK_AUSENTE. Este é o
// único arquivo da ponte que fala com o recurso de webhooks, e só com GET e POST (o teste de
// arquitetura confere). A URL tem o segredo: nunca vai para log, tráfego ou alerta.

const caminhoWebhooks = "/webhooks"

// gatilhosWebhook: os do cadastro feito à mão em 27/10. O retrato da estratégia sorder que a ponte lê
// é o que a referência da API descreve para o algo.changed; com os dois cadastrados, chegou em todos
// os passos da 234339 (28/10). A conferência de 03:50 de 28/10 recadastrou só o order.all.
var gatilhosWebhook = []string{"order.all", "algo.changed"}

type cadastroWebhook struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	Triggers []string `json:"triggers"`
}

// conferirWebhook: uma conferência (tarefa da fila). v1.32 §4: o texto diz qual conferência foi
// (depois do login, a da abertura...); o cadastro ausente na primeira do dia, na tolerância da
// abertura, recadastrado e conferido completo, vai para a linha da abertura sem crítico.
func (p *Ponte) conferirWebhook(ctx context.Context) {
	p.mu.Lock()
	por := p.confPor
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.conferindoWebhook = false
		p.mu.Unlock()
	}()
	faltam, ids, n, ok := p.listarWebhooks(ctx)
	if !ok {
		p.linhaAbertura("sem conferencia (o GET do cadastro sem resposta valida)")
		return
	}
	p.rotacionarDesconhecidos(ctx, ids)
	if len(faltam) == 0 {
		p.marcarWebhook(true, false)
		p.ouv.Resolver("FLEXSCAN_WEBHOOK_AUSENTE")
		p.linhaAbertura("presente")
		return
	}
	agora := p.rel.Agora()
	pregao := p.diaDePregao(agora)
	p.mu.Lock()
	tolerado := p.webhookToleradoLocked(agora, pregao, faltam)
	p.mu.Unlock()
	p.marcarWebhook(false, false)
	// ausente ou incompleto: cadastra a nossa com os gatilhos que faltam (os outros n cadastros ficam)
	gatilhos := strings.Join(faltam, ",")
	corpo := map[string]any{"target": map[string]any{"type": "user", "id": p.cfg.Usuario}, "url": p.cfg.WebhookURL,
		"triggers": faltam}
	t0 := time.Now()
	r := p.cli.pedir(ctx, http.MethodPost, caminhoWebhooks, corpo)
	if r.Status == http.StatusUnauthorized {
		p.semSessao("401 depois de novo login")
	}
	p.linhaGravada(TrafegoWebhookCadastro, msgCadastro, statusDe(r), duracaoDe(r, time.Since(t0)),
		comResposta(fmt.Sprintf("recadastro (%s; %d outro(s) cadastro(s) do usuario)", gatilhos, n), r))
	if r.Status == http.StatusOK || r.Status == http.StatusCreated {
		p.guardarDaResposta(r, "recadastro")
	} else {
		texto := fmt.Sprintf("[flexscan] webhook sem %s no cadastro da Flexscan (%s) e o recadastro falhou (%s): so a consulta segura as execucoes", gatilhos, porTexto(por), r.TextoErro())
		slog.Warn("flexscan: recadastro do webhook falhou", "status", r.Status, "erro", r.TextoErro())
		p.ouv.Alertar("FLEXSCAN_WEBHOOK_AUSENTE", "FLEXSCAN_WEBHOOK_AUSENTE", texto)
		p.linhaAbertura("ausente e o recadastro falhou (FLEXSCAN_WEBHOOK_AUSENTE)")
		return
	}
	slog.Warn("flexscan: webhook ausente do cadastro: recadastrado", "por", por, "tolerado", tolerado)
	p.marcarWebhook(false, true)
	// confere de novo: completo, o alerta se resolve (fica o registro de que faltava)
	completo := false
	if faltam, _, _, ok := p.listarWebhooks(ctx); ok && len(faltam) == 0 {
		completo = true
	}
	if tolerado && completo {
		p.mu.Lock()
		rs := p.resumoLocked(agora)
		rs.webhook = "webhook recadastrado (ausente na " + porTexto(por) + "; a Flexscan limpa os webhooks de madrugada)"
		rs.pendente = true
		p.mu.Unlock()
		p.marcarWebhook(true, false)
		p.linhaAbertura("")
		return
	}
	p.ouv.Alertar("FLEXSCAN_WEBHOOK_AUSENTE", "FLEXSCAN_WEBHOOK_AUSENTE", "[flexscan] webhook sem "+gatilhos+" no cadastro da Flexscan ("+porTexto(por)+"): recadastrado")
	if completo {
		p.marcarWebhook(true, false)
		p.ouv.Resolver("FLEXSCAN_WEBHOOK_AUSENTE")
		p.linhaAbertura("ausente, recadastrado (FLEXSCAN_WEBHOOK_AUSENTE)")
		return
	}
	p.linhaAbertura("incompleto depois do recadastro (FLEXSCAN_WEBHOOK_AUSENTE)")
}

// listarWebhooks: o GET; faltam = os gatilhos que nenhum cadastro da nossa URL tem; ids = os dos
// cadastros da nossa URL (v1.37: a rotação do secret); ok falso = não conferido (erro:
// webhook_cadastrado fica null). O GET mostra o secret mascarado; ele não é lido.
func (p *Ponte) listarWebhooks(ctx context.Context) (faltam, ids []string, outros int, ok bool) {
	t0 := time.Now()
	r := p.cli.pedir(ctx, http.MethodGet, caminhoWebhooks, nil)
	dur := duracaoDe(r, time.Since(t0))
	if r.Status == http.StatusUnauthorized {
		p.semSessao("401 depois de novo login")
	}
	if r.Status != http.StatusOK {
		slog.Warn("flexscan: conferência do webhook sem resposta válida", "status", r.Status, "erro", r.TextoErro())
		p.mu.Lock()
		p.webhookCad = nil
		p.mu.Unlock()
		p.linhaGravada(TrafegoWebhookCadastro, msgCadastro, statusDe(r), dur, comResposta("conferencia", r))
		return nil, nil, 0, false
	}
	var l struct {
		Records []cadastroWebhook `json:"records"`
	}
	if err := decodificar(r.Corpo, &l); err != nil {
		p.linhaGravada(TrafegoWebhookCadastro, msgCadastro, r.Status, dur, "conferencia: lista ilegivel")
		return nil, nil, 0, false
	}
	var nossos []string
	nossa := false
	for _, c := range l.Records {
		if c.URL == p.cfg.WebhookURL {
			nossa = true
			nossos = append(nossos, c.Triggers...)
			ids = append(ids, c.ID)
		} else {
			outros++
		}
	}
	for _, g := range gatilhosWebhook {
		if !slices.Contains(nossos, g) {
			faltam = append(faltam, g)
		}
	}
	situacao := "presente"
	switch {
	case !nossa:
		situacao = "ausente"
	case len(faltam) > 0:
		situacao = "incompleto, sem " + strings.Join(faltam, ",")
	}
	p.linhaGravada(TrafegoWebhookCadastro, msgCadastro, r.Status, dur,
		fmt.Sprintf("conferencia: %s (%d outro(s) cadastro(s) do usuario)", situacao, outros))
	return faltam, ids, outros, true
}

// v1.37 (assinatura.go): o secret só da resposta do cadastro, só em memória.

// respostaSegredo: o id e o secret da resposta do POST /webhooks e da rotação. Nada desta resposta
// vai para o tráfego (o comResposta dos 2xx só usa o resumo nosso).
type respostaSegredo struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// guardarDaResposta: o secret do recadastro (com a assinatura ligada). Sem secret na resposta (a
// Flexscan sem a assinatura), nada a guardar: os webhooks chegam sem os headers.
func (p *Ponte) guardarDaResposta(r Resposta, onde string) bool {
	if !p.assinaturaLigada() {
		return false
	}
	var rs respostaSegredo
	if decodificar(r.Corpo, &rs) != nil || rs.ID == "" || rs.Secret == "" {
		slog.Warn("flexscan: resposta do cadastro sem id ou secret: a assinatura não é conferida para ele", "onde", onde)
		return false
	}
	p.mu.Lock()
	p.guardarSegredoLocked(rs.ID, rs.Secret, p.rel.Agora())
	p.mu.Unlock()
	return true
}

// rotacionarDesconhecidos: os nossos cadastros cujo secret a ponte não conhece (o restart, ou um
// cadastro feito por fora) ganham um secret novo pela rotação, no mesmo id — sem cadastro duplicado.
// Os ids que sumiram do GET (a limpeza da madrugada) são esquecidos.
func (p *Ponte) rotacionarDesconhecidos(ctx context.Context, ids []string) {
	if !p.assinaturaLigada() {
		return
	}
	p.mu.Lock()
	p.esquecerCadastrosLocked(ids)
	sem := p.semSegredoLocked(ids)
	p.mu.Unlock()
	for _, id := range sem {
		t0 := time.Now()
		r := p.cli.pedir(ctx, http.MethodPost, caminhoWebhooks+"/"+url.PathEscape(id)+"/secret", map[string]any{})
		if r.Status == http.StatusUnauthorized {
			p.semSessao("401 depois de novo login")
		}
		ok := (r.Status == http.StatusOK || r.Status == http.StatusCreated) && p.guardarDaResposta(r, "rotacao")
		p.mu.Lock()
		if ok {
			p.assin.rotacoes++
		} else {
			p.assin.rotFalhas++
		}
		p.mu.Unlock()
		resumo := "rotacao do secret do cadastro " + idCurto(id)
		if !ok && r.Status/100 == 2 {
			resumo += ": resposta sem secret"
		}
		p.linhaGravada(TrafegoWebhookCadastro, msgCadastro, statusDe(r), duracaoDe(r, time.Since(t0)), comResposta(resumo, r))
		if !ok {
			slog.Warn("flexscan: rotação do secret do webhook falhou: a assinatura dele não é conferida", "status", r.Status, "erro", r.TextoErro())
		}
	}
}

// idCurto: o fim do id do cadastro (o id não é segredo; só encurta a linha).
func idCurto(id string) string {
	if len(id) > 8 {
		return "..." + id[len(id)-8:]
	}
	return id
}

func (p *Ponte) marcarWebhook(cadastrado, recadastrado bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.webhookCad = &cadastrado
	agora := p.rel.Agora()
	if cadastrado {
		p.diaWebhookOK = diaDe(agora) // v1.32 §4: daqui em diante, um sumiço hoje é crítico
	}
	if cadastrado || !recadastrado {
		p.webhookConfEm = agora
	}
	if recadastrado {
		p.webhookRecadEm = agora
	}
}

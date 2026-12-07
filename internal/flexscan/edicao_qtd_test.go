package flexscan

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// F4 (E3, SPEC-TECNICA-F4-QTD-N §5): a edição aceita vale com a quantidade que a Flexscan mostra (a
// 38 do 150=5), não com a pedida; diferente → o aviso; sem a quantidade no retrato (0), a pedida.
func TestEdicaoAceitaComOutraQtd(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	casos := []struct {
		nome       string
		fonte      string
		qtdRetrato int
		qtd38      string
		comAviso   bool
	}{
		{"consulta com a pedida", "consulta", 3, "3", false},
		{"consulta com a antiga (qtty ignorado)", "consulta", 1, "1", true},
		{"webhook com a antiga (qtty ignorado)", "webhook", 1, "1", true},
		{"webhook sem TargetQtty", "webhook", 0, "3", false},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			p := &Ponte{ordens: map[string]*ordemP{}}
			stop, lim := decimal.NewFromInt(129510), decimal.NewFromInt(129410)
			o := &ordemP{nome: "KM-P-1-1", clAtual: "KM-P-1-1", id: "77", tipo: "4", qtd: 1, stop: stop, preco: lim,
				pend: &pendencia{tipo: 'G', cl: "KM-P-1-2", qtd: 3, stop: stop, preco: lim, saiu: true, quando: t0, enviada: t0}}
			e := Estado{Fonte: c.fonte, Fase: FaseViva, Qtd: c.qtdRetrato, Preco: lim, Stop: stop, ID: "77"}
			if c.fonte == "consulta" {
				e.Bruto, e.Quando = "5", t0.Add(time.Second)
			} else {
				e.Edicao = EdicaoAceita
			}
			msgs, av := p.fundirLocked(o, e, c.fonte)
			var achou bool
			for _, m := range msgs {
				if m.Texto(150) != "5" {
					continue
				}
				achou = true
				if m.Texto(38) != c.qtd38 {
					t.Fatalf("150=5 com 38=%s, esperava %s", m.Texto(38), c.qtd38)
				}
			}
			if !achou {
				t.Fatalf("sem o 150=5: %v", msgs)
			}
			if (len(av) > 0) != c.comAviso {
				t.Fatalf("avisos %d, esperava aviso=%v", len(av), c.comAviso)
			}
			if o.pend != nil {
				t.Fatalf("a pendência fica resolvida")
			}
		})
	}
}

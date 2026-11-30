package flexscan

import (
	"encoding/json"
	"testing"
)

// v1.36.6: as recusas reconhecidas pelo texto. "Finalizado" com 400 ou 403 (a BTG REAL e o simulador
// respondem 403); o horário com qualquer 4xx; nenhuma das duas com 2xx, 5xx ou sem resposta.
func TestRecusasPeloTexto(t *testing.T) {
	resp := func(st int, titulo string) Resposta {
		c, _ := json.Marshal(ErroAPI{Codigo: 4003, Titulo: titulo})
		return Resposta{Status: st, Corpo: c}
	}
	const fin = "order cannot be canceled because it is in the state: Finalizado"
	const hor = "Order rejected: outside trading hours"
	for _, c := range []struct {
		st       int
		texto    string
		fin, hor bool
	}{
		{400, fin, true, false}, {403, fin, true, false}, {404, fin, false, false}, {500, fin, false, false},
		{400, hor, false, true}, {403, hor, false, true}, {422, hor, false, true}, {202, hor, false, false},
		{500, hor, false, false}, {0, hor, false, false}, {403, "forbidden", false, false},
	} {
		r := resp(c.st, c.texto)
		if finalizadaNoTexto(r) != c.fin || foraDoHorario(r) != c.hor {
			t.Errorf("%d %q: finalizada %v (quer %v), fora do horário %v (quer %v)", c.st, c.texto,
				finalizadaNoTexto(r), c.fin, foraDoHorario(r), c.hor)
		}
	}
}

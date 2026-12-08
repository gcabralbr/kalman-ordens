# SPEC técnica: a perda do dia no SIMULADOR desligada por padrão (`LIMITE_PERDA_DIA_PTS`, 0 = desligada)

08/12/2026. Branch `perda-dia-sim` (worktree `../kalman-ordens-perda`), a partir do `main` (`a823c8c`,
o que roda na .53: F4 `4838edb5026f` + 1ª etapa do HMAC). Mudança aprovada pelo George em 08/12
(repassada pelo kalmanwin-8d). **Código só depois do ok desta SPEC.**

## 1. O achado (08/12 10:38:52)

Com o 5725 em 200 contratos no SIMULADOR, a instância entrou em `PARADA BLOQUEAR (auto)` por "perda do
dia -100730 pts". A causa:

- **Chave:** `LIMITE_PERDA_DIA_PTS`, padrão 1500 (`internal/config/config.go:258`). O REAL não usa a
  perda do dia desde a v1.36 (D7).
- **Cálculo:** `resultadoDoDia` (`internal/motor/motor.go:1428`) soma o resultado da **instância**, de
  todos os uids juntos: o realizado (saída − entrada) × qtd mais o aberto marcado a mercado. A unidade
  é pontos × contratos, apesar do rótulo "pts". Com N contratos, o limite dispara N vezes mais cedo:
  -100730 com 200 contratos são uns 504 pts por contrato, praticamente um stop de 500 pts.
- **Onde é conferido:** a cada tick (`tick.go:85` → `verificarPerdaDoDia`, `tick.go:409`) e a cada
  entrada (`entrada.go:428`, código `PERDA_DIARIA`). Ao disparar, a instância inteira fica em BLOQUEAR:
  todos os uids, as entradas vivas canceladas, a posição mantida.
- **O `retomar` não adianta:** a perda realizada continua, e o tick seguinte reativa a parada. A parada
  fica gravada sem dia (`chaveEstado("parada")`), então atravessa o restart e a virada. Decisão do
  George para 08/12: sem restart nem mudança no env; o George roda o `retomar` do SIMULADOR em 09/12
  antes das 09:00.
- O disjuntor do 5725 no Kalman não falhou: o limite diário dele estava em R$ 60.000 para o teste.

## 2. A mudança

O controle de perda é o disjuntor do Kalman, por uid, como no REAL (D7). No serviço:

- **`LIMITE_PERDA_DIA_PTS` ≤ 0 = desligada; o padrão passa de 1500 para 0.** Desligada, nem o tick nem
  a entrada conferem a perda do dia: sem `PARADA` automática e sem recusa `PERDA_DIARIA`.
- **Ligada (> 0), tudo igual a hoje** (pontos × contratos da instância). O George pode religar pelo env
  sem versão nova.
- **Fica como está:** a parada manual (`parar`/`zerar`/`retomar`, `POST /parada`), o
  `limites.resultado_dia_pts` do /saude (informativo) e os outros limites do SIMULADOR (posição 200,
  qtd, ritmo, entradas do dia, recusas → parada). O REAL não muda.
- Sem mudança no contrato com o Kalman.

Hoje um 0 no env faria o contrário: qualquer resultado ≤ 0 pararia a instância. Por isso o "≤ 0 =
desligada" é explícito no código e no `service.env.example`.

## 3. Implementação e tamanho

| o quê | onde | tamanho |
|---|---|---|
| padrão 0 | `internal/config/config.go:258` | 1 linha |
| desligada com ≤ 0 | `internal/motor/tick.go` (`verificarPerdaDoDia`) e `internal/motor/entrada.go` (a conferência da entrada) | ~4 linhas + comentário |
| teste de config | `internal/config` (o padrão 0; o valor do env continua valendo) | ~15 linhas |
| roteiro novo **162-perda-do-dia-desligada** | SIMULADOR sem a chave: uma operação de N contratos que perde muito (pts × contratos muito acima de 1500) → sem `PARADA`, a entrada seguinte aceita, `resultado_dia_pts` no /saude; e com `LIMITE_PERDA_DIA_PTS=0` explícito, o mesmo | ~40 linhas; `TestTodosOsRoteirosLeem` 171 → 172 |
| roteiros 15 e 159 | já põem a chave (300 e 600): continuam provando a parada **ligada**, sem mudança. O 119 (SIMULADOR −10) e o 136 (parada por recusas, não por perda) não dependem dela | 0 (só o comentário do 15, "ligada pelo env") |
| docs | `deploy/service.env.example` (padrão 0, "≤ 0 = desligada", "o controle é o disjuntor do Kalman por uid"); `docs/ALERTAS.md` (`PERDA_DIARIA`: só com a chave > 0) | ~10 linhas |

**Total: ~6 linhas de Go, 1 roteiro novo e docs; meia jornada com a suíte.** A suíte completa
(`-race`, memória e MariaDB) roda fora de 08:30–14:30. Algum roteiro antigo pode ter passado da
perda de 1500 sem pôr a chave e conferir a parada sem dizer, como o 154 antes da F4. Se a suíte achar um
caso assim, ele ganha `config LIMITE_PERDA_DIA_PTS=…` explícito.

## 4. Instalação (por pacote, depois das 14:30, com o ok do George)

Pré-requisitos:

1. **(kalmanwin-8d, no Kalman)** antes de instalar, conferir que todo uid com ordens no SIMULADOR tem o
   limite diário configurado no Kalman, e o que o Kalman faz com o limite 0 ou vazio. Sem isso, a
   instalação não segue.
2. A suíte completa com `FIM rc=0` no commit do pacote.
3. **O env da .53:** se o `service.env` tiver `LIMITE_PERDA_DIA_PTS=` explícito, o padrão novo não
   vale. O roteiro de instalação vai ter a conferência (`sudo grep` com o filtro de segredos) e, se a
   linha existir, a remoção com cópia do env, como na F4.
4. A parada gravada de 08/12: o `retomar` do SIMULADOR em 09/12 antes das 09:00 (decisão do George). Se
   a instalação vier antes, a parada continua gravada e precisa do `retomar` depois do restart.

O REAL sem posição, como sempre (o restart derruba o processo inteiro).

# PROPOSTA F4 — mais de 1 contrato por ordem (kalman-ordens)

07/12/2026. Aprovada pelo George em 07/12 para codar E1–E4 (§6.0), na branch f4-qtd-n a partir da
hmac-webhook (0700e60; o binário instalado é o c73fcccd543f). Os roteiros são 150–161 (148 e 149 já
existem na hmac-webhook). Combinada com o CC do KalmanWIN (kalmanwin-8d).
Caso de origem: u5725 (SIMULADOR, Flexscan), perfil Moderado de 10 contratos, saiu com 1 nas
ops 235011 e 235014 (ENTRADA_EXECUTADA qtd_total=1 às 10:05:47). O 1 vem do Kalman:
`CONTRATOS_REAL = 1` em `ordens_reais.py`. O serviço não tem nenhum 1 fixo no motor.

## 1. O que o kalman-ordens já faz com qtd = N

| Ponto | PnT (FIX) | Flexscan | Prova |
|---|---|---|---|
| Entrada com N | `entrada.go:157,620` (38=N) | `ponte.go:868` (`qtty`=N) | 02, 96, 143, 145 |
| Fills parciais pelo CumQty | `recebe.go:200-209,402-443` | fusão consulta+webhook `ponte.go:1209-1241` | 02, 96 |
| Stop seguindo cada fill (uma 1014 só, replace até a qtd executada, stop no médio) | `protecao.go:30,38,71` | idem, por PUT `qtty` | 02, 96 |
| Entrada parcial que expira/cancela: `ENTRADA_ENCERRADA qtd_final` = executada, posição parcial protegida | `recebe.go:648-662` | idem | 02, 96 |
| Ajuste do stop (TRSP, STOP_MANUAL, R5): troca só o gatilho, mantém qtd = posição | `ajuste.go:122-160` | idem | só com 1 |
| Saída do gestor e Encerrar do admin: sempre a posição toda | `saida.go:74,216`; replace com `p.Qtd` `saida_replace.go:123` | DELETE da stop + POST limitada de `abs(pos)` | 143, 145 |
| 1014 que executa parte: o resto sai pela 1031 / POST só do que falta | `saida_replace.go:181-197` (v1.36.5 D1) | STOP_FURADO + POST do resto | 143, 144, 145 |
| Conciliação / mass status / restart | CumQty e 38 genéricos, `conciliacao.go:236,380` | `ponte.go:1534-1684` (38, 14, 153) | só com 1 |
| Resultado: `pnl_pts` = pontos × qtd | `motor.go:334-353`; `ZERADA.pnl_pts` | idem | 02 (−600 × 2 = −1200), 143 |

Eventos com qtd que o Kalman já recebe: `ENTRADA_EXECUTADA` (`qtd` = delta, `qtd_total`,
`preco_medio`), `ENTRADA_ENCERRADA` (`qtd_final`), `PROTEGIDA` / `PROTECAO_AJUSTADA` (`qtd`),
`PROTECAO_DISPARADA` (`qtd_enviada`), `SAIDA_EXECUTADA` (`qtd` = delta). `ZERADA` não tem qtd,
mas o `pnl_pts` dele **já vem multiplicado pela qtd**.

## 2. O limite de qtd hoje

- **REAL:** nenhum (v1.36 D7, `entrada.go:375-379`: no REAL o `verificarLimites` retorna logo depois
  da janela e só confere as mensagens por minuto; não chega em `QTD_MAXIMA` nem em `POSICAO_MAXIMA`,
  nem nos limites do uid). Os `REAL_LIMITE_*` que estão no env da .53 (`REAL_LIMITE_QTD_ORDEM=1`,
  `REAL_LIMITE_POSICAO_MAX=1`) **não são lidos como limite**. O único uso delas é `avisosLimiteReal`
  (`config/ambientes.go:29-33,112-121`), que só escreve na partida o aviso "REAL_LIMITE_QTD_ORDEM
  ignorada: sem limites de negocio no REAL (v1.36, D7)" (no journal, por exemplo, 30/11 15:05:55).
  Portanto o `REAL_LIMITE_POSICAO_MAX=1` não trava N > 1. Com o E1, a única conferência de qtd no
  REAL passa a ser `qtd ≤ qtd_max`. Proposta de limpeza, a critério do George: na instalação da F4, tirar as
  `REAL_LIMITE_*` do env. Elas não fazem nada e confundem quem lê o arquivo.
- **SIMULADOR:** `LIMITE_QTD_ORDEM` (padrão **1**, `config.go:253`) e o `qtd_max_ordem` da
  habilitação do uid (0 = sem); recusa `QTD_MAXIMA`. Junto: `LIMITE_POSICAO_MAX` (padrão 200,
  soma de todos os uids da instância) e o `posicao_max` do uid → `POSICAO_MAXIMA`.
  O valor na .53 não é legível pelo usuário gammaquant (`/etc/kalman-ordens/service.env`):
  conferir com `sudo grep -E '^LIMITE_(QTD_ORDEM|POSICAO_MAX)=' /etc/kalman-ordens/service.env`.

### Proposta (D1): o teto é o do Kalman

O POST `/entrada` ganha o campo opcional **`qtd_max`**: o `GESTAO_CONTRATOS_MAX_USUARIO` vigente
no Kalman no momento do envio.

- Com `qtd_max` (módulo KALMAN, nos dois ambientes): `qtd_max` inteiro ≥ 1, senão `CAMPO_INVALIDO`;
  `qtd > qtd_max` → `QTD_MAXIMA` ("qtd N > qtd_max M do Kalman"). O `LIMITE_QTD_ORDEM` e o
  `qtd_max_ordem` do uid **não** se aplicam a essa entrada. É uma conferência de coerência do
  próprio Kalman (pega um perfil mal lido), não um limite de negócio do serviço, então o D7 do REAL continua de pé.
- Sem `qtd_max`: como hoje. É isso que deixa instalar o serviço antes do Kalman.
- A boleta do admin (módulo BOLETA) continua com o `LIMITE_QTD_ORDEM`.
- `LIMITE_POSICAO_MAX` (200, soma da instância) e o `posicao_max` do uid continuam como trava
  contra defeito no SIMULADOR. **Decisão do George:** com até 15 por uid, 14 uids posicionados
  juntos já passam de 200. Subir para quanto?

Alternativa sem código: subir o `LIMITE_QTD_ORDEM` no env da .53 para 15. Funciona, mas é um teto
fixo do serviço que fica para trás se o admin mudar o parâmetro do Kalman. Só serve como ponte.

## 3. O que falta (nos dois conectores)

**E1 — o teto do Kalman** (seção 2). `entrada.go` (campo e `verificarLimites`), o contrato do POST no
LEIA/SPEC, 1 roteiro (qtd 10 com `qtd_max` 15 passa; 16 recusa; sem `qtd_max` → `LIMITE_QTD_ORDEM`;
REAL com `qtd_max`). Pequeno.

**E2 — PnT: o furo depois de um fill parcial da 1014 fora da saída por replace.** Hoje o relógio do
"disparou e nenhum fill chegou" só recomeça a cada fill parcial na saída por replace
(`recebe.go:429`, condição `op.saidaRep != nil`). Fora dela (a stop do servidor disparou sozinha,
executou 1 de N e parou), `verificarFuro` (`tick.go:283`) exige `QtdExec == qtdNoDisparo` e nunca
mais vale. O resto só sai pela reserva (preço além do limite por `ESPERA_STOP_S`). Proposta: o
fill parcial da 1014 disparada recomeça o relógio sempre; sem fill novo em `ESPERA_STOP_S`, STOP_FURADO
cancela o resto e manda a 1031 do que falta. Uma linha + roteiro. Pequeno.

**E3 — Flexscan: a edição aceita não confere a quantidade.** `ponte.go:1256-1269` aceita o PUT olhando
só o stop/preço (webhook) ou o orderStatus 5 (consulta) e grava `o.qtd = pd.qtd`. Se a Flexscan
aceitar o preço e ignorar o `qtty`, a stop fica com menos contratos que a posição sem ninguém ver.
Proposta: na aceitação, conferir `TargetQtty` (webhook) / `quantity` (consulta) contra `pd.qtd`;
diferente → não aplica a qtd, alerta `PROTECAO_QTD_DIVERGENTE` e a invariante recria/ajusta. Médio-pequeno.

**E4 — roteiros que faltam com N** (o código é genérico, falta prova):
ajuste/TRSP com N e durante entrada parcial; restart com a 1014 parcial; mass status recuperando
fill parcial de ordem KM; `ENTRADA_TARDIA` com N; `EXPIRADA` (39=C) com parcial; saída do gestor
com a entrada ainda viva e parcial; perda do dia com N (SIMULADOR); Flexscan com
`FLEXSCAN_CONFIRMAR_FILL=1` (o de produção; o 96 desliga); parcial na saída limitada Flexscan com
repreço por PUT; D2 "Finalizado" com N; conta D- com N. Cerca de 9 roteiros. É o grosso.

**E5 — prova ao vivo no SIMULADOR Flexscan** (o SIM-2 da SPEC-FLEXSCAN-v1, ainda aberto): o formato real
do parcial (consulta e webhook) e a semântica do `qtty` no PUT (total, como o FIX, ou o restante?).
Roteiro de teste com 2 contratos no u5725 e depois com 10. O parcial não se força: o WIN costuma executar
tudo num fill. Se não vier parcial, fica registrado que não veio.

Fica como está (decisão da v1, não muda na F4): a saída é sempre total. `SAIDA` com `qtd` menor só
gera log (`saida.go:74`). O preço do delta é aproximado quando dois parciais chegam numa só
observação da Flexscan (`ponte.go:1236`); o médio da posição fica certo.

## 4. O lado do Kalman (para o kalmanwin-8d; nada a mudar aqui)

- A entrada manda `qtd` = contratos do perfil, limitado pelo `GESTAO_CONTRATOS_MAX_USUARIO`, e `qtd_max` = esse parâmetro.
- Posição = `qtd_total` do último `ENTRADA_EXECUTADA` ou `qtd_final` do `ENTRADA_ENCERRADA`, e não a
  qtd pedida: a entrada pode encerrar parcial.
- A `SAIDA` pode mandar a qtd executada ou omitir: o serviço sempre zera tudo.
- **`ZERADA.pnl_pts` já vem × qtd**: em R$ = `pnl_pts × VALOR_PONTO`, sem multiplicar de novo pelos contratos.
- O POST não muda além do `qtd` e do `qtd_max`: `stop_pts` é por contrato (distância do médio), e
  TRSP/STOP_MANUAL/R5 só mexem no gatilho. A folga do D11 dividida por N é conta do Kalman.

## 5. Tamanho e ordem

| Etapa | O que muda | Arquivos | Tamanho |
|---|---|---|---|
| E1 teto do Kalman | campo `qtd_max` no pedido; < 1 → `CAMPO_INVALIDO` "qtd_max deve ser >= 1"; `qtd > qtd_max` → `QTD_MAXIMA` antes do retorno do D7; com `qtd_max`, o `LIMITE_QTD_ORDEM`, o `qtd_max_ordem` e o `posicao_max` do uid não valem para o KALMAN (§6.1); sem `qtd_max`, como hoje | `internal/motor/entrada.go`; `internal/cenario/executor.go` (`qtd_max=` no comando `entrada`); `deploy/LEIA.md` e o contrato do POST; tirar as `REAL_LIMITE_*` do `deploy/service.env.example` | ~30 linhas de Go + docs; roteiro **150-qtd-max-do-kalman** (SIMULADOR: 10 com teto 15 passa, 16 recusa, 0 recusa, sem `qtd_max` → `LIMITE_QTD_ORDEM`; REAL: 16 com teto 15 recusa, 10 passa) |
| E2 furo PnT depois de parcial | `recebe.go:429`: o fill parcial da 1014 disparada recomeça o relógio sempre, não só com `saidaRep`; sem fill novo em `ESPERA_STOP_S`, o `stopFurado` (`tick.go:357`) cancela o resto e a 1031 sai do que falta. Com 1 contrato não muda nada (não existe parcial) | `internal/motor/recebe.go` | ~3 linhas; roteiro **151-stop-servidor-parcial-pnt** (1014 de 3 disparada, executa 1 e para, STOP_FURADO e 1031 de 2) |
| E3 qtd na edição Flexscan | na aceitação do PUT, conferir `TargetQtty` (webhook) / `quantity` (consulta) com `pd.qtd`; diferente → não grava a qtd, alerta `PROTECAO_QTD_DIVERGENTE` e a invariante corrige | `internal/flexscan/ponte.go` (~1256-1269), `internal/flexscan/falso/falso.go` (modo que ignora o `qtty`), teste de unidade em `internal/flexscan` | ~40 linhas de Go + ~60 de teste; roteiro **152-flexscan-put-ignora-qtty** |
| E4 roteiros com N | só teste | `cenarios/153` a `161` | 9 roteiros: **153** ajuste/TRSP com N e durante a entrada parcial (PnT); **154** restart com a 1014 parcial; **155** mass status recuperando fill parcial de ordem KM; **156** `ENTRADA_TARDIA` com N; **157** `EXPIRADA` (39=C) com parcial; **158** saída do gestor com a entrada viva e parcial; **159** perda do dia com N (SIMULADOR); **160** Flexscan com `CONFIRMAR_FILL=1`: parcial de entrada e saída limitada parcial com repreço por PUT; **161** Flexscan "Finalizado" (D2) com N |
| E5 prova ao vivo | SIM-2: formato real do parcial e semântica do `qtty` no PUT | roteiro em `docs/` | u5725 no SIMULADOR Flexscan, 2 contratos, depois o perfil; 1–2 pregões |

Total do serviço: ~75 linhas de Go de produto, ~60 de teste de unidade, 12 roteiros novos (150–161)
e docs. Em tempo: E1–E3 cerca de 1 dia, E4 cerca de 2 dias, a suíte completa fora da janela 08:30–14:30,
e a instalação por pacote. Uma versão só, com o número a definir (a v1.37 está parada desde 24/11).

Ordem: uma versão (v1.38 ou o número que vier) com E1–E4, a suíte limpa fora do pregão, e
instalação na .53 pelo pacote. **O serviço antes do Kalman**: sem `qtd_max` o serviço se comporta como
hoje. Depois o Kalman com N no **SIMULADOR Flexscan** (E5: 2 contratos, depois o perfil),
e o PnT/REAL só depois disso. Se o Kalman mandar N antes, o serviço recusa com `QTD_MAXIMA`:
falha visível, sem ordem.

## 6. Decisões do George (07/12, versão final, repassadas pelo kalmanwin-8d)

1. `qtd_max` no POST: aprovado.
2. Teto 0: opção (d.a). O Kalman não pede a entrada e mostra falha de configuração. O POST nunca leva
   `qtd_max` 0. Mesmo assim o serviço recusa `qtd_max` < 1 (ou não inteiro) com
   `CAMPO_INVALIDO`, texto "qtd_max deve ser >= 1".
3. E1, E2 e E3 na mesma versão, com os roteiros do E4.
4. `LIMITE_POSICAO_MAX` do SIMULADOR no padrão (200) por ora. O env da .53 não tem nenhuma `LIMITE_*`
   do SIMULADOR, então valem os padrões do código (`LIMITE_QTD_ORDEM=1`).

O ok para codar ainda falta. A F4 do Kalman só começa depois de o serviço estar instalado.

### 6.0 Decisões finais (07/12, repassadas pelo kalmanwin-8d)

1. Na instalação, sai do env (com backup do arquivo, e o passo vai no roteiro de instalação):
   `REAL_LIMITE_QTD_ORDEM`, `REAL_LIMITE_POSICAO_MAX`, `REAL_LIMITE_PERDA_DIA_PTS`,
   `REAL_LIMITE_ENTRADAS_DIA` e `REAL_LIMITE_ENTRADAS_MIN`. O `qtd_max` é a única trava de qtd no REAL.
2. Sem trava da posição total no REAL por ora. O D7 fica.
3. E1–E4 numa versão só, com o §6.1: com `qtd_max` no POST, o serviço pula `LIMITE_QTD_ORDEM`,
   `hab.QtdMaxOrdem` e `hab.PosicaoMax`. `qtd_max` < 1 → `CAMPO_INVALIDO` "qtd_max deve ser >= 1".
   O roteiro 150 tem o passo "habilitação antiga". O Kalman só começa depois do serviço instalado.
4. Registro: o teste com N no REAL depende de margem na conta 4582351 (hoje ~R$ 500, compartilhada
   pelo 1450 e pelo 5725). O George decide isso antes da etapa REAL.

## 6.1 As travas do uid no SIMULADOR com o `qtd_max` (pergunta do George, 07/12)

**Hoje.** Quem confere a qtd e a posição é `verificarLimites` (`internal/motor/entrada.go:369`), chamado
em `entrada.go:129` com a habilitação `hab` do (uid, ambiente). No SIMULADOR as conferências são:
- `entrada.go:380`: `qtd > LIMITE_QTD_ORDEM` (padrão 1, sem chave no env da .53) → `QTD_MAXIMA`;
- `entrada.go:384`: posição da instância + `qtd` > `LIMITE_POSICAO_MAX` (200) → `POSICAO_MAXIMA`;
- `entrada.go:388`: `hab.QtdMaxOrdem > 0 && qtd > hab.QtdMaxOrdem` → `QTD_MAXIMA` (limite do uid);
- `entrada.go:391-395`: `hab.PosicaoMax > 0` e posição do uid + `qtd` > `hab.PosicaoMax` → `POSICAO_MAXIMA`.

No REAL nenhuma delas vale (retorno do D7 em `:375-379`). O `qtd_max_ordem` gravado na aprovação do
REAL (`aprovacao_rotas.go:31`) fica só como registro: não há outra leitura dele (grep `QtdMaxOrdem`).
No SIMULADOR, ao contrário do REAL, o uid pode ter mais de uma operação aberta
(`recusaOperacaoAberta`, `entrada.go:345`, só no REAL).

**Valores do 5725.** Não dá para ver daqui: a CLI lê o DSN do `service.env`, que só root e o grupo
kalman-ordens leem. O George confere com
`sudo /opt/kalman-ordens/kalman-ordens usuario listar | grep 'uid=5725 '`
A saída não tem segredo: são as linhas `uid= ambiente= habilitado= posicao_max= qtd_max= conectores=`, mais
estado, corretora e conta no REAL. `0` = sem limite do uid. A habilitação feita sem `-qtd-max` e sem
`-posicao-max` fica 0/0.

**Com o E1 (proposta, decidida aqui para a prova sem ajuste manual).** Quando o POST traz `qtd_max`
(módulo KALMAN), o serviço pula as três travas de qtd e de posição por uid:
`LIMITE_QTD_ORDEM`, `hab.QtdMaxOrdem` e `hab.PosicaoMax`. Fica `qtd ≤ qtd_max` e, no SIMULADOR,
o `LIMITE_POSICAO_MAX` da instância (200, trava contra defeito; decisão 4).
- Por que a posição do uid também: com `qtd_max` 2 e um `posicao_max` antigo de 1 na habilitação, a
  entrada de 2 seria recusada com `POSICAO_MAXIMA`, e a prova E5 só passaria depois de alguém mexer na
  habilitação. Isso é o "ajuste manual escondido" que o George não quer. O teto do uid passa a ser o do Kalman.
- Sem `qtd_max` (a boleta do admin, ou o Kalman antigo), as quatro travas continuam como hoje.
- A habilitação não é alterada por ninguém: nem pela F4 nem à mão. Os campos `posicao_max`/`qtd_max` dela
  continuam valendo para a boleta.

**Prova (roteiro 150, passo "habilitação antiga").** SIMULADOR com Flexscan falso, sem nenhum
`config LIMITE_*` (os padrões do código, `LIMITE_QTD_ORDEM=1`):
1. uid habilitado com 0/0 (`habilita U conectores=flexscan`): POST qtd 2 com `qtd_max` 2 → aceita, POST
   Flexscan `qtty` 2.
2. uid habilitado com `qtd_max=1 posicao_max=1`: POST qtd 2 com `qtd_max` 2 → aceita (as travas do uid
   foram puladas).
3. o mesmo uid sem `qtd_max` no POST, qtd 2 → `QTD_MAXIMA` (comportamento de hoje).
4. POST qtd 3 com `qtd_max` 2 → `QTD_MAXIMA`; `qtd_max` 0 → `CAMPO_INVALIDO` "qtd_max deve ser >= 1".

## 7. O REAL: as `REAL_LIMITE_*` do env da .53

**(a) Não são lidas como limite.** O env da .53 tem `REAL_LIMITE_QTD_ORDEM=1` e `REAL_LIMITE_POSICAO_MAX=1`
(e as outras três `REAL_LIMITE_*`). Desde a v1.36 (D7) o binário não as usa como limite.
- `internal/config/ambientes.go:29-33`: a lista `chavesLimiteReal` só serve a `avisosLimiteReal`
  (`:112-121`), que gera o aviso "… ignorada: sem limites de negocio no REAL (v1.36, D7)". Não há outra
  leitura dessas chaves no código (`grep REAL_LIMITE internal cmd`).
- `internal/motor/entrada.go:375-379`: no REAL, o `verificarLimites` retorna logo depois da janela,
  só com o limite de mensagens por minuto. Não chega em `QTD_MAXIMA`, `POSICAO_MAXIMA`, limites do uid,
  perda do dia nem entradas por dia.
- A partida atual da .53 é a das 15:05:55 de 30/11: PID 3776109, `ActiveEnterTimestamp=Mon 2026-11-30
  15:05:55`, versão c73fcccd543f (a 1ª etapa do HMAC). Não houve outra partida desde então. O journal
  dessa partida mostra os cinco avisos:
  `nov 30 15:05:55 … kalman-ordens[3776109]: … level=WARN msg=configuração aviso="REAL_LIMITE_QTD_ORDEM ignorada: sem limites de negocio no REAL (v1.36, D7)"`
  `nov 30 15:05:55 … kalman-ordens[3776109]: … level=WARN msg=configuração aviso="REAL_LIMITE_POSICAO_MAX ignorada: sem limites de negocio no REAL (v1.36, D7)"`
  (e o mesmo para `PERDA_DIA_PTS`, `ENTRADAS_DIA` e `ENTRADAS_MIN`).
- Por isso o 1450 (PnT) e o 5725 (Flexscan) ficaram posicionados juntos no REAL: o
  `REAL_LIMITE_POSICAO_MAX=1` não faz nada. As chaves ficaram no env da v1.35, quando valiam.

**(b) Proposta para o REAL depois da F4:**
- As `REAL_LIMITE_*` continuam sem valer (o D7 fica) e **saem do env** na instalação da F4. Elas
  enganam quem lê o arquivo, como enganaram agora. O aviso na partida continua no código para o caso de
  alguém pôr de volta.
- O `qtd_max` do Kalman passa a ser a **única trava de qtd** no REAL: `qtd ≤ qtd_max`, conferido antes
  do retorno do D7.
- A posição no REAL fica travada por **uid**, não no total:
  - uma operação aberta por uid (`UID_COM_OPERACAO_ABERTA`, que o D7 manteve) × qtd ≤ `qtd_max`, ou seja,
    até `qtd_max` contratos por uid;
  - cada uid opera na própria conta da corretora, e a margem da corretora recusa o que não cabe
    (`REJEITADA_CORRETORA`, v1.36.2).
- Não existe trava da **posição total da instância** no REAL. Se o George quiser uma, é uma decisão
  nova contra o D7, por exemplo `REAL_POSICAO_MAX_TOTAL` como trava contra defeito. Não está incluída no
  tamanho abaixo.

Texto original das decisões pendentes: (a) D1, campo `qtd_max` ou a ponte pelo env; (b) o valor do
`LIMITE_POSICAO_MAX` do SIMULADOR; (c) se E2/E3 entram na mesma versão do E1 ou antes;
(d) o teto 0 do Kalman ("sem teto", hoje só no paper): se o Kalman omitir o `qtd_max`, o serviço
volta ao `LIMITE_QTD_ORDEM`, o oposto de "sem teto". Duas opções: (d.a, do Kalman) com teto 0 o
Kalman não pede a entrada; (d.b, nossa) o Kalman manda `qtd_max: 0` e o serviço aceita 0 como "sem
teto do Kalman" (sem conferência de qtd; ficam as travas de posição).
Referência do lado Kalman: `~/meus_scripts/KalmanWIN-f4/docs/SPEC-F4-QTD-N-KALMAN.md`
(branch docs/spec-f4-qtd-n, febe442).

## 8. Contrato (o que muda para o Kalman)

- `POST /ordens` ENTRADA e item de entrada do `POST /sinais`: campo novo opcional **`qtd_max`** (inteiro).
  - `qtd_max` < 1 ou não inteiro → `CAMPO_INVALIDO` ("qtd_max deve ser >= 1").
  - `qtd > qtd_max` → `QTD_MAXIMA` ("qtd N > qtd_max M do cliente"), nos dois ambientes, depois da janela
    de entradas e antes do retorno do D7. Conta para a Parada das recusas como os outros limites.
  - Com `qtd_max`, no SIMULADOR, o `LIMITE_QTD_ORDEM` e os limites `qtd_max_ordem`/`posicao_max` da
    habilitação do uid não valem; o `LIMITE_POSICAO_MAX` da instância vale.
  - Sem `qtd_max`, nada muda.
- O `/sinais` recusa campo desconhecido no item (`DisallowUnknownFields`), e o `/ordens` também: um
  Kalman que mande `qtd_max` para um serviço antigo recebe `CAMPO_INVALIDO`. Por isso o serviço é
  instalado antes do Kalman.
- O `qtd_max` só vale na ENTRADA. No item de saída do `/sinais` ele é campo desconhecido.
- A idempotência (C1) compara o corpo inteiro: o reenvio da mesma entrada precisa repetir o mesmo
  `qtd_max`.
- Alerta novo: `PROTECAO_QTD_DIVERGENTE` (Flexscan: a stop aceita com outra qtd; é seguido de
  `PROTECAO_RECRIADA`).

## 9. Implementação (07/12, branch f4-qtd-n)

- E1: `motor.go` (`Pedido.QtdMax`), `sinais.go` (`itemEntrada.QtdMax`), `entrada.go` (validação e
  `verificarLimites`). Roteiro 150.
- E2: `recebe.go` (o relógio do furo recomeça a cada fill parcial da 1014 disparada, com ou sem a saída
  por replace). Roteiro 151.
- **E2b, achado ao escrever o 154:** `ajustarProtecao` fazia o replace da 1014 com `qtd = posição`.
  Com a 1014 já executada em parte (1 de 3) e sem 39=B (o REAL do PnT não manda), o tick seguinte via
  `p.Qtd` 3 ≠ posição 2 e mandava um 35=G com 38=2. Como a 38 é a quantidade total, ficaria só 1 aberto
  para uma posição de 2. Agora compara e manda executado + posição (`protecao.go`): com a 1014 parcial, o
  tick não mexe nela. Isso só acontece com N > 1. A saída já fazia assim (`saida.go`: `s.QtdExec + |pos|`).
  O ajuste manual (TRSP) nesse estado já era recusado (`SEM_PROTECAO`, "operação em saída"); o 154
  confere as duas coisas.
- E3: `flexscan/ponte.go` (na aceitação da edição vale a qtd do retrato; diferente → aviso no tráfego);
  `motor/recebe.go` (`replaceConfirmado` com a 38: na Flexscan, diferente da pedida → alerta, cancel com
  `canceladaPorQtd` e recriação pela P8); `flexscan/falso` (`IgnorarQtty`, verbo `flx_ignora_qtty`).
  Teste de unidade `internal/flexscan/edicao_qtd_test.go`. Roteiro 152. O alerta entrou no catálogo
  (`alerta.go`, não crítico: o `PROTECAO_RECRIADA` crítico vem em seguida) e em `docs/ALERTAS.md`.
- E4: roteiros 153–161. O executor ganhou `qtd_max=` no `entrada` e `e=OP:LADO:UID:QTD:QTD_MAX` e
  `ambiente=` no `sinal`.
- `deploy/service.env.example`: sem as `REAL_LIMITE_*`.

## 10. Aceite no SIMULADOR Flexscan (E5, 08/12)

Instalada na .53 em 07/12 15:05 (`4838edb5026f`); no `main` desde 07/12 (`978d590`).

- **Aceita no SIMULADOR Flexscan com 10 contratos** (5725, `S-1117150`, WINZ26; operações 235022,
  235024, 235025 e seguintes), cobrindo entrada, ajuste do stop (TRSP), stop manual, stop executada,
  saída e virada. Todos os fills vieram com `delta=10 cum=10`, num retrato só e com o preço médio de
  vários níveis. Não houve nenhum `PROTECAO_QTD_DIVERGENTE` nem nenhum WARN "saída parcial tratada
  como total". A etapa de 2 contratos não aconteceu, porque o Moderado do 5725 estava em 10.
- **Execução parcial na Flexscan:** não foi vista ao vivo. **O suporte da Flexscan confirmou (08/12):**
  a ordem simples (SO, o `POST /orders`) não tem clip; o parcial só acontece se o livro não tiver
  quantidade até o limite da ordem (ex.: compra de 150 com 100 no livro). Com o teto de 15 no WIN, o
  parcial natural deve ser raro. O `MaxFloor` existe só no `POST /algos` (`sorder`), que o serviço não usa.
- **Decisão do George (08/12): nada a codar.** O parcial fica coberto pelos roteiros 150–161 (Flexscan
  falsa e PnT). A semântica do `qtty` na edição (o SIM-2) continua sem prova ao vivo; se a Flexscan
  ignorar o `qtty`, o E3 alerta (`PROTECAO_QTD_DIVERGENTE`) e recria a stop com a posição.
- **Pendente:** o SIMULADOR PnT com N e o REAL com N. O REAL depende da margem da conta 4582351 e de
  decisão do George.

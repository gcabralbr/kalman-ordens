# hmac-webhook na .53, 1ª etapa: a assinatura em `observa` só no SIMULADOR (o REAL como hoje)

Preparado em 30/11. **Data a combinar, depois das 14:30.** O George lê antes de rodar. Os comandos com
`sudo` são do George e estão numerados de **U1** a **U6**; a lista está no §8.

- **Branch:** `hmac-webhook` (worktree `../kalman-ordens-hmac`), a partir da v1.36.5 (`f1da7d2`), com o `main` da v1.36.6 (instalada em 30/11) trazido em `a721a3c`.
- **Binário:** `c73fcccd543f` e sha256 `cf17abacd6b945dc4cf8ba2093e68a91e90717fa2c06dd53b73a4b2673ae81a8` (`dist/kalman-ordens` da worktree, `scripts/build.sh`).
  Suíte completa em `c73fccc`: **FIM rc=0**, 30/11 14:09:50–14:28:50, nenhum FAIL
  (`var/suite-hmac-20261130-agora.log`, com `nice -n 19`; o George liberou depois da zeragem). Um commit
  deste roteiro depois dela só muda docs; o binário continua `c73fcccd543f`.
- **Pré-requisito:** a suíte completa (`-race`, memória e MariaDB) com `FIM rc=0` no commit final. Ela
  roda fora de 08:30–14:30 e entra no §0.2 antes da data.
- **Quando:** depois da zeragem (14:30), com o REAL sem posição e o Kalman sem abrir entradas. É um
  restart. Dentro da janela da GAMMAQ2 (até 17:55), ela cai por ~2 s e loga de novo. **A Flexscan precisa
  estar dentro da agenda dela** (`FLEXSCAN_JANELA`, até 18:30), para o cadastro do webhook ser conferido
  na subida.
- **Duração:** de 10 a 15 minutos.

## 0. O que entra

| o quê | SIMULADOR | REAL (PnT e Flexscan BTG) |
|---|---|---|
| **A assinatura HMAC** (`FLEXSCAN_WEBHOOK_ASSINATURA`) | **`observa`**: o secret vem da resposta do cadastro e fica só em memória. Na subida, com o cadastro presente, ele é rotacionado no mesmo id (`POST /webhooks/{id}/secret`), sem um cadastro novo. Todo webhook é conferido e contado, e **todos passam** (200) | **`desligada`**: o REAL lê só a `REAL_FLEXSCAN_BTG_WEBHOOK_ASSINATURA`, que não existe. Nada muda: sem rotação, nada é conferido |
| **A stop confirmada pela consulta** (`FLEXSCAN_CONFIRMAR_STOP`, o pedido da .51) | **ligada** (o padrão): a stop executada ou cancelada pelo webhook só dispara a consulta imediata, e vale a consulta. O fill ou o cancel chega ao motor ~0,3–0,4 s depois do webhook | **desligada** pela `REAL_FLEXSCAN_CONFIRMAR_STOP=0` (U3): como hoje, o webhook da stop é aplicado direto |
| **Os avisos da assinatura** | em `observa`, só um WARN no journal, um por dia e por classe. **Nada no Telegram** | nenhum |
| **A fonte de saúde** (a/b/c) | os dois ambientes: o texto separado por tipo de erro (sem resposta / HTTP nnn / ilegível); um AVISO no journal na partida, se a URL do `/saude` da fonte não responder; a `saude_url` e o último resultado na `fonte` do `/saude` | igual |

- **A `PRECOS_SAUDE_URL` (o 9096):** já saiu do `service.env` em 26/11, no E5 do webhook REAL. Este
  roteiro só confere no §1 que ela não voltou.
- **Contrato com o Kalman: sem mudança.** O `/saude` ganha o bloco `flexscan.webhook_assinatura` e os
  campos `fonte.saude_url` e `fonte.saude_ultimo` (SPEC-ORDENS-v1.28 §1).
- **O alerta novo** é o `FLEXSCAN_WEBHOOK_ASSINATURA`, não crítico, e só em `exige`, que não entra nesta
  etapa. Sem migração. Sem mudança na unidade.
- **Duas chaves novas** no `service.env` (U3): `FLEXSCAN_WEBHOOK_ASSINATURA=observa` e
  `REAL_FLEXSCAN_CONFIRMAR_STOP=0`.

### 0.1 Quem é afetado

| quem | durante | depois |
|---|---|---|
| **kalman-ordens** (SIMULADOR e REAL) | um restart (U4), de segundos; o relogin das duas credenciais da Flexscan (e da GAMMAQ2, até 17:55); no SIMULADOR, uma rotação do secret | o do §0. No REAL, nada muda no caminho das ordens |
| **O notifier da Flexscan** (SIMULADOR) | o secret do cadastro `flx_gammaquant` muda na rotação | assina com o secret novo. Os testes do notifier valem a partir daqui (§4) |
| **O Kalman** | nada (sem posição, sem efeito) | nada muda no contrato |
| **Principal, telas e o vigia-stop** | não reiniciam (o vigia avisa por segundos que o serviço não responde) | nada muda |

### 0.2 A suíte e o binário (eu, antes da data, fora de 08:30–14:30)

```bash
cd /home/gammaquant/kalman-ordens-hmac && git status --short      # vazio (árvore limpa)
setsid nohup bash -c 'cd /home/gammaquant/kalman-ordens-hmac && scripts/teste-completo.sh; echo "FIM rc=$?"' \
  > /home/gammaquant/kalman-ordens/var/suite-hmac-$(date +%Y%m%d-%H%M%S).log 2>&1 &
# depois do FIM rc=0:
scripts/build.sh && sha256sum dist/kalman-ordens && dist/kalman-ordens versao
```
O resultado (log, commit e sha256) entra no topo deste roteiro, e vai ao George antes da data.

### 0.3 A volta

O binário da v1.36.6 (`kalman-ordens.a3d0f462db48`, guardado no U1) e o `service.env` de antes (U2),
com restart (§7). Sem banco. A rotação do secret do SIMULADOR não precisa voltar: com a assinatura
`desligada`, o secret não é usado.

## 1. Antes (sem mudar nada)

```bash
date; /opt/kalman-ordens/kalman-ordens versao               # a3d0f462db48 (a v1.36.6)
sha256sum /home/gammaquant/kalman-ordens-hmac/dist/kalman-ordens   # cf17abacd6b945dc4cf8ba2093e68a91e90717fa2c06dd53b73a4b2673ae81a8
/home/gammaquant/kalman-ordens-hmac/dist/kalman-ordens versao        # c73fcccd543f
curl -s 127.0.0.1:9092/saude | jq -c '{versao, ambientes_permitidos, criticos: .alertas_criticos,
  pos: [.ambientes[] | .posicao], div: [.ambientes[] | .divergente], vivas: [.ambientes[] | .ordens_vivas]}'
#   posições 0; divergente false; criticos {}; vivas null
curl -s 127.0.0.1:9092/saude | jq -c '{sim: .ambientes.SIMULADOR.flexscan | {logado, webhook_cadastrado}, btg: .ambientes.REAL.flexscan_corretoras.BTG | {logado, webhook_cadastrado}}'
#   logado true e webhook_cadastrado true nos dois (dentro da agenda da Flexscan)
sudo grep -cE '^(REAL_)?(PRECOS_SAUDE_URL|FLEXSCAN_WEBHOOK_ASSINATURA|FLEXSCAN_CONFIRMAR_STOP)' /etc/kalman-ordens/service.env
#   0 (nenhuma das três; a PRECOS_SAUDE_URL saiu em 26/11). Só a contagem, sem as linhas
```
Se houver posição, ordem viva, crítico, DIVERGENTE ou um número diferente de 0 no último comando, pare e
me chame.

## 2. Guardar o que está instalado

**U1**: o binário da v1.36.6.
```bash
sudo cp -a /opt/kalman-ordens/kalman-ordens /opt/kalman-ordens/kalman-ordens.a3d0f462db48
```

**U2**: o `service.env` de agora (com as permissões).
```bash
sudo cp -a /etc/kalman-ordens/service.env /etc/kalman-ordens/service.env.antes-hmac-etapa1
```

## 3. Instalar

**U3**: as duas chaves no fim do `service.env`. Nenhum valor secreto é digitado.
```bash
printf '%s\n' '# hmac-webhook, 1ª etapa: observa só no SIMULADOR; a stop confirmada pela consulta só no SIMULADOR' \
  'FLEXSCAN_WEBHOOK_ASSINATURA=observa' 'REAL_FLEXSCAN_CONFIRMAR_STOP=0' \
  | sudo tee -a /etc/kalman-ordens/service.env > /dev/null
sudo diff /etc/kalman-ordens/service.env.antes-hmac-etapa1 /etc/kalman-ordens/service.env | grep -Ev 'SENHA|SEGREDO|TOKEN|CHAVE|KEY|USUARIO|DSN|WEBHOOK_URL'
#   3 linhas novas (o comentário e as duas chaves), nenhuma removida
sudo stat -c '%a %U:%G' /etc/kalman-ordens/service.env.antes-hmac-etapa1 /etc/kalman-ordens/service.env
#   as mesmas permissões e o mesmo dono nos dois
```

**U4**: o binário e o restart.
```bash
sudo install -o root -g root -m 755 /home/gammaquant/kalman-ordens-hmac/dist/kalman-ordens /opt/kalman-ordens/kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # c73fcccd543f
sudo systemctl restart kalman-ordens
```

Sem sudo, ~20 s depois:
```bash
sleep 20; systemctl is-active kalman-ordens                  # active
systemctl show kalman-ordens -p NRestarts | cat              # NRestarts=0
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -E 'subindo|no ar|migra|flexscan: login|login recusado|concilia|webhook|AVISO|DIVERGENTE|PARADA|ERROR' | cut -c1-220
#   "subindo" e "no ar" com c73fcccd543f; "migrações: nenhuma pendente"; os logins de partida OK
#   (flx_gammaquant e btg_gammaquant); as conciliações com 0 divergência e posição 0; nenhum AVISO
#   da fonte (a "fonte de preço não respondeu na partida"); nenhum DIVERGENTE, PARADA ou ERROR
curl -s 127.0.0.1:9092/saude | jq -c '{versao, criticos: .alertas_criticos, pos: [.ambientes[] | .posicao]}'
#   versao c73fcccd543f, criticos {}, posições 0
```
**No Telegram:** só as `CONCILIACAO` da partida e o aviso do vigia. Nenhum CRITICO. Pode vir um
`FLEXSCAN_WEBHOOK_AUSENTE` "recadastrado", se a Flexscan tiver limpado o cadastro (como no E6 de 26/11).

**Atenção ao login REAL da Flexscan:** se vier "login recusado" ou "User password blocked", **não
reinicie de novo**: siga o ESTADO-2026-11-23 §7.1 e me chame.

## 4. Conferir

**4.1 O modo e a rotação** (sem sudo):
```bash
curl -s 127.0.0.1:9092/saude | jq -c '{sim: .ambientes.SIMULADOR.flexscan.webhook_assinatura | {modo, segredos_conhecidos, segredo_obtido_em, rotacoes, rotacoes_falhas},
  btg: .ambientes.REAL.flexscan_corretoras.BTG.webhook_assinatura | {modo, segredos_conhecidos, rotacoes}}'
#   sim: modo observa, segredos_conhecidos 1, segredo_obtido_em de agora, rotacoes 1 (ou 0, se houve
#        o recadastro), rotacoes_falhas 0
#   btg: modo desligada, segredos_conhecidos 0, rotacoes 0
H=$(date +%F)T
curl -s "127.0.0.1:9092/flexscan/trafego?ambiente=SIMULADOR&limite=200" | jq -r --arg h "${H}$(date -d '-5min' +%H:%M)" '.mensagens[] | select(.em >= $h) | select(.tipo == "WEBHOOK_CADASTRO") | "\(.em) \(.status_http) \(.resumo)"'
#   a "rotacao do secret do cadastro <id curto>" com 200 (ou o POST do recadastro)
```
Com `rotacoes_falhas` 1 e `segredos_conhecidos` 0, os webhooks do SIMULADOR vão contar como
`sem_segredo`, e passam assim mesmo (`observa`). Me chame; não é preciso voltar.

**4.2 O secret em lugar nenhum** (só as contagens, nenhuma linha):
```bash
journalctl -u kalman-ordens --since '-10min' --no-pager | grep -cE '[0-9a-f]{64}'          # 0
curl -s "127.0.0.1:9092/flexscan/trafego?ambiente=SIMULADOR&limite=500" | grep -cE '[0-9a-f]{64}'   # 0
curl -s 127.0.0.1:9092/saude | grep -cE '[0-9a-f]{64}'                                       # 0
```

**4.3 O primeiro webhook do SIMULADOR** (uma ordem no SIMULADOR, ou o teste do notifier):
```bash
curl -s 127.0.0.1:9092/saude | jq -c '.ambientes.SIMULADOR.flexscan.webhook_assinatura | {ultima, ultimos_headers, ultima_em, contagem}'
#   ultima "valida"; ultimos_headers só os NOMES (X-Iflex-Signature,X-Iflex-Timestamp,X-Iflex-Webhook-Id); contagem.valida >= 1
curl -s "127.0.0.1:9092/flexscan/trafego?ambiente=SIMULADOR&limite=500" | jq -r --arg h "${H}$(date -d '-10min' +%H:%M)" '.mensagens[] | select(.em >= $h) | select(.tipo == "WEBHOOK") | "\(.em) \(.status_http) \(.resumo)"' | tail -5
#   cada linha termina com "[assinatura valida; X-Iflex: X-Iflex-Signature,X-Iflex-Timestamp,X-Iflex-Webhook-Id]"
journalctl -u kalman-ordens --since today --no-pager | grep 'assinatura não válida' | cut -c1-220
#   nada; um WARN (um por dia e classe) se o notifier mandar algo que não vale, com a classe e só os nomes dos headers
```
O que olhar nos testes do notifier: a `contagem` por classe (`valida`, `valida_anterior`, `sem_headers`,
`incompleta`, `prefixo`, `timestamp`, `sem_segredo`, `assinatura`). Em `observa`, nenhuma classe barra
o webhook.

**4.4 O REAL como antes:**
```bash
curl -s 127.0.0.1:9092/saude | jq -c '.ambientes.REAL | {sessao_logada, posicao, divergente, parada, canais: (.canais|map_values(.estado))}'
#   sessao_logada true (até 17:55); posicao 0; divergente false; parada null
for u in 1450 35 5725; do curl -s "127.0.0.1:9092/usuarios/$u/destino?ambiente=REAL" | jq -c --arg u $u '{uid: $u} + (.ambientes.REAL | {conector, conta, pode_enviar, codigo})'; done
#   1450 PNT 4582351, 35 PNT 5094181, 5725 FLEXSCAN D-4582351
curl -s "127.0.0.1:9092/flexscan/trafego?ambiente=REAL&corretora=BTG&limite=200" | jq -r --arg h "${H}$(date -d '-10min' +%H:%M)" '.mensagens[] | select(.em >= $h) | "\(.em) \(.tipo) \(.status_http) \(.resumo)"' | grep -ciE 'assinatura|rotacao'
#   0 (no REAL nada é conferido nem rotacionado)
```

**4.5 A fonte de saúde (c):**
```bash
curl -s 127.0.0.1:9092/saude | jq -c '{fonte: (.fonte | {saude_url, saude_ultimo}), sim: (.ambientes.SIMULADOR.fonte | {saude_url, saude_ultimo})}'
#   saude_url null (sem a PRECOS_SAUDE_URL) ou host:porta/rota, nunca com esquema nem segredo
```

## 5. Depois (eu)

- o `instalado-migracoes.sh c73fcccd543f` (sem migração nova);
- o ESTADO e a memória;
- **sem merge no `main`**: a branch continua até a 2ª etapa (o REAL), que é decisão do George depois dos
  testes do notifier e de alguns pregões em `observa`. Na 2ª etapa: `REAL_FLEXSCAN_BTG_WEBHOOK_ASSINATURA`,
  a retirada da `REAL_FLEXSCAN_CONFIRMAR_STOP=0` e, mais tarde, o `exige`.

## 6. O vigia

Sem mudança: o `vigia-stop` continua observando as stops do PnT.

## 7. Como voltar

**U5**: o `service.env` e o binário de antes, e o restart.
```bash
sudo cp -a /etc/kalman-ordens/service.env.antes-hmac-etapa1 /etc/kalman-ordens/service.env
sudo install -o root -g root -m 755 /opt/kalman-ordens/kalman-ordens.a3d0f462db48 /opt/kalman-ordens/kalman-ordens
sudo systemctl restart kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # a3d0f462db48
sudo grep -cE '^(FLEXSCAN_WEBHOOK_ASSINATURA|REAL_FLEXSCAN_CONFIRMAR_STOP)' /etc/kalman-ordens/service.env   # 0
```
Também é um login REAL da Flexscan (o aviso do §3 vale).

**Só voltar a assinatura**, sem trocar o binário: tirar a linha `FLEXSCAN_WEBHOOK_ASSINATURA=observa`
(ou pôr `desligada`) e reiniciar (**U6**, com o mesmo diff filtrado do U3).

## 8. Os comandos com sudo, em ordem

| nº | § | o que faz | muda algo? |
|---|---|---|---|
| — | 1 | conta as três chaves no `service.env` (sem mostrar linhas) | não |
| U1 | 2 | guarda o binário da v1.36.6 (`kalman-ordens.a3d0f462db48`) | grava a cópia |
| U2 | 2 | guarda o `service.env` (`service.env.antes-hmac-etapa1`) | grava a cópia |
| U3 | 3 | as duas chaves no fim do `service.env`; diff filtrado e permissões | **muda o env** |
| U4 | 3 | instala o binário e reinicia | **troca o binário e reinicia o serviço** |
| U5 | 7 | volta o env e o binário, e reinicia | só se precisar |
| U6 | 7 | só a assinatura desligada, e reinicia | só se precisar |

## 9. Resultado

**Instalada em 30/11 às 15:05:55** pelo George (U1–U4), conferida por ele. U5/U6 não foram precisos.

- `versao` `c73fcccd543f`; `NRestarts=0`; logins da Flexscan OK (o do REAL foi o 2º do dia, depois do de
  14:06 da v1.36.6, sem bloqueio); conferência do webhook nos dois ambientes; conciliações 0/0.
- **§4.1:** SIMULADOR `observa`, `segredos_conhecidos` 1, `rotacoes` 1, `rotacoes_falhas` 0; BTG
  `desligada`, 0, 0.
- **§4.2:** os três zeros (nenhum secret no journal, no tráfego nem no /saude).
- **§4.4:** o REAL igual (35 `REAL_REVOGADO`, como decidido).
- **§4.3 (01/12, George): concluído.** Boleta `1201091405` (5725, SIMULADOR, `S-1117150`, C 1 lim 180085):
  - POST 09:14:05.095 → WEBHOOK 09:14:05.270 `VIVA` `[assinatura valida; X-Iflex: X-Iflex-Signature,X-Iflex-Timestamp,X-Iflex-Webhook-Id]`;
  - DELETE 09:14:48.550 → CONSULTA `CANCELADA` 09:14:48.935 → WEBHOOK 09:14:49.586 `CANCELADA` `[assinatura valida]`;
  - `contagem`: `valida` 2, as outras classes 0; nenhum "assinatura não válida" no journal; posições `[0,0]`.
  - **A renovação diária funciona:** o secret usado foi o do recadastro das 08:02 de 01/12 (a Flexscan
    limpou o cadastro de madrugada; `segredo_obtido_em` 08:02:00, `rotacoes_falhas` 0).
- **Próximo:** alguns pregões em `observa` no SIMULADOR com o 5725 ligado; depois, a proposta da 2ª
  etapa (o REAL em `observa`), com roteiro próprio.
- Volta guardada: `/opt/kalman-ordens/kalman-ordens.a3d0f462db48` e o `service.env.antes-hmac-etapa1`.

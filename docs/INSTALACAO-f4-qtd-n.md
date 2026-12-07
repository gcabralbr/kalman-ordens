# F4 na .53: mais de 1 contrato por ordem (E1–E4) e a limpeza das `REAL_LIMITE_*` do env

Preparado em 07/12. **Data a combinar, depois das 14:30.** O George lê antes de rodar. Os comandos com
`sudo` são do George e estão numerados de **U1** a **U5**; a lista está no §8.

- **Branch:** `f4-qtd-n` (worktree `../kalman-ordens-f4`), a partir da `hmac-webhook` (`0700e60`), que é a
  instalada (`c73fcccd543f`, 1ª etapa do HMAC). SPEC: `docs/SPEC-TECNICA-F4-QTD-N.md`.
- **Binário:** `4838edb5026f` e sha256 `08e4bcf79e75e442e8d63d89a054f87a2e2d6268004bf5f98b89202e0ab80c7b` (`dist/kalman-ordens` da worktree, `scripts/build.sh`).
  Suíte completa em `4838edb`: **rc=0, todos os pacotes ok, com -race e MariaDB; internal/cenario 1072 s, 171 roteiros** (`var/suite-f4-20261207-143527.log, 07/12 14:35–14:55`). O commit
  seguinte da branch só preenche este documento (o binário é o do `4838edb`). Sem migração nova.
- **Pré-requisito:** a suíte completa (`-race`, memória e MariaDB) com `FIM rc=0` no commit final. Ela
  roda fora de 08:30–14:30.
- **Quando:** depois da zeragem (14:30), com o REAL sem posição e o Kalman sem abrir entradas. É um
  restart. Dentro da janela da GAMMAQ2 (até 17:55), ela cai por ~2 s e loga de novo. A Flexscan precisa
  estar dentro da agenda dela (até 18:30), para o cadastro do webhook ser conferido na subida.
- **Duração:** uns 10 minutos.

## 0. O que entra

| o quê | SIMULADOR | REAL |
|---|---|---|
| **E1, o `qtd_max` do Kalman** (campo opcional da entrada, no `/ordens` e no `/sinais`) | com ele: `qtd ≤ qtd_max`, e o `LIMITE_QTD_ORDEM` (1) e os limites da habilitação do uid não valem; sem ele, como hoje | com ele: `qtd ≤ qtd_max` (a única trava de qtd); sem ele, como hoje (D7) |
| **E2, o furo do PnT depois de um fill parcial da 1014** | — (o PnT só opera no REAL) | a stop do servidor que executa parte e para: sem fill novo em `ESPERA_STOP_S`, o STOP_FURADO cancela o resto e a 1031 sai do que falta |
| **E2b, o replace da 1014 com executado + posição** | igual | o ajuste do stop numa 1014 já executada em parte vai com a 38 total |
| **E3, a qtd na edição aceita da Flexscan** | a stop aceita com outra qtd que a pedida → `PROTECAO_QTD_DIVERGENTE`, cancel e recriação | igual (Flexscan BTG) |
| **A limpeza do env** (U3) | — | saem as 5 `REAL_LIMITE_*`, que não são lidas desde a v1.36 (só geram o aviso "ignorada" na partida) |

- **Enquanto o Kalman manda 1 contrato e sem `qtd_max`, nada muda no caminho das ordens.** E2, E2b e E3
  só agem com mais de 1 contrato.
- **Contrato com o Kalman:** o campo novo `qtd_max` (SPEC §8). O Kalman só passa a mandá-lo depois desta
  instalação: o serviço de hoje recusa o campo desconhecido com `CAMPO_INVALIDO`.
- **Alerta novo:** `PROTECAO_QTD_DIVERGENTE` (só Flexscan, só com N > 1). Sem migração. Sem mudança na
  unidade. Nenhuma chave nova no env.

### 0.1 Quem é afetado

| quem | durante | depois |
|---|---|---|
| **kalman-ordens** (SIMULADOR e REAL) | um restart (U4), de segundos; o relogin das credenciais da Flexscan (e da GAMMAQ2, até 17:55); no SIMULADOR, a rotação do secret do HMAC (como em toda partida desde 30/11) | o do §0 |
| **O Kalman** | nada (sem posição, sem efeito) | pode mandar `qtd_max` e N contratos: a F4 do lado dele começa no SIMULADOR Flexscan (u5725, 2 contratos) |
| **Principal, telas e o vigia-stop** | não reiniciam (o vigia avisa por segundos que o serviço não responde) | nada muda |

### 0.2 A suíte e o binário (eu, fora de 08:30–14:30)

```bash
cd /home/gammaquant/kalman-ordens-f4 && git status --short      # vazio (árvore limpa)
setsid nohup bash -c 'cd /home/gammaquant/kalman-ordens-f4 && nice -n 19 scripts/teste-completo.sh; echo "FIM rc=$?"' \
  > /home/gammaquant/kalman-ordens/var/suite-f4-$(date +%Y%m%d-%H%M%S).log 2>&1 < /dev/null &
# depois do FIM rc=0:
scripts/build.sh && sha256sum dist/kalman-ordens && dist/kalman-ordens versao
```

### 0.3 A volta

O binário de hoje (`kalman-ordens.c73fcccd543f`, guardado no U1) e o `service.env` de antes (U2), com
restart (§7). Sem banco.

## 1. Antes (sem mudar nada)

```bash
date; /opt/kalman-ordens/kalman-ordens versao               # c73fcccd543f (a 1ª etapa do HMAC)
sha256sum /home/gammaquant/kalman-ordens-f4/dist/kalman-ordens   # 08e4bcf79e75e442e8d63d89a054f87a2e2d6268004bf5f98b89202e0ab80c7b
/home/gammaquant/kalman-ordens-f4/dist/kalman-ordens versao        # 4838edb5026f
curl -s 127.0.0.1:9092/saude | jq -c '{versao, ambientes_permitidos, criticos: .alertas_criticos,
  pos: [.ambientes[] | .posicao], div: [.ambientes[] | .divergente], vivas: [.ambientes[] | .ordens_vivas]}'
#   posições 0; divergente false; criticos {}; vivas null
sudo grep -oE '^REAL_LIMITE_[A-Z_]+' /etc/kalman-ordens/service.env
#   só os NOMES, sem os valores: as 5 (QTD_ORDEM, POSICAO_MAX, PERDA_DIA_PTS, ENTRADAS_DIA, ENTRADAS_MIN)
```
Se houver posição, ordem viva, crítico, DIVERGENTE, ou uma lista diferente das 5 chaves no último
comando, pare e me chame.

## 2. Guardar o que está instalado

**U1**: o binário de hoje.
```bash
sudo cp -a /opt/kalman-ordens/kalman-ordens /opt/kalman-ordens/kalman-ordens.c73fcccd543f
```

**U2**: o `service.env` de agora (com as permissões).
```bash
sudo cp -a /etc/kalman-ordens/service.env /etc/kalman-ordens/service.env.antes-f4
```

## 3. Instalar

**U3**: tirar as 5 `REAL_LIMITE_*` (as linhas ativas; as comentadas ficam). Nenhum valor é mostrado.
```bash
sudo sed -i -E '/^REAL_LIMITE_(QTD_ORDEM|POSICAO_MAX|PERDA_DIA_PTS|ENTRADAS_DIA|ENTRADAS_MIN)=/d' /etc/kalman-ordens/service.env
sudo diff /etc/kalman-ordens/service.env.antes-f4 /etc/kalman-ordens/service.env | sed -E 's/^([^=]*(SENHA|SEGREDO|TOKEN|CHAVE|KEY|USUARIO|DSN)[^=]*=).*/\1(oculto)/I'
#   só 5 linhas "<" (as REAL_LIMITE_*), nenhuma ">"
sudo grep -c '^REAL_LIMITE_' /etc/kalman-ordens/service.env      # 0
sudo stat -c '%a %U:%G' /etc/kalman-ordens/service.env.antes-f4 /etc/kalman-ordens/service.env
#   as mesmas permissões e o mesmo dono nos dois
```

**U4**: o binário e o restart.
```bash
sudo install -o root -g root -m 755 /home/gammaquant/kalman-ordens-f4/dist/kalman-ordens /opt/kalman-ordens/kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # 4838edb5026f
sudo systemctl restart kalman-ordens
```

Sem sudo, ~20 s depois:
```bash
sleep 20; systemctl is-active kalman-ordens                  # active
systemctl show kalman-ordens -p NRestarts | cat              # NRestarts=0
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -E 'subindo|no ar|migra|flexscan: login|login recusado|concilia|AVISO|DIVERGENTE|PARADA|ERROR' | cut -c1-220
#   "subindo" e "no ar" com 4838edb5026f; "migrações: nenhuma pendente"; os logins de partida OK; as
#   conciliações com 0 divergência e posição 0; nenhum DIVERGENTE, PARADA ou ERROR
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -c 'REAL_LIMITE_.* ignorada'   # 0 (antes, 5)
curl -s 127.0.0.1:9092/saude | jq -c '{versao, criticos: .alertas_criticos, pos: [.ambientes[] | .posicao]}'
#   versao 4838edb5026f, criticos {}, posições 0
```
**No Telegram:** só as `CONCILIACAO` da partida e o aviso do vigia. Nenhum CRITICO.

**Atenção ao login REAL da Flexscan:** se vier "login recusado" ou "User password blocked", **não
reinicie de novo**: siga o ESTADO-2026-11-23 §7.1 e me chame.

## 4. Conferir

**4.1 O REAL e o SIMULADOR como antes:**
```bash
curl -s 127.0.0.1:9092/saude | jq -c '.ambientes.REAL | {sessao_logada, posicao, divergente, parada, canais: (.canais|map_values(.estado))}'
#   sessao_logada true (até 17:55); posicao 0; divergente false; parada null
for u in 1450 35 5725; do curl -s "127.0.0.1:9092/usuarios/$u/destino?ambiente=REAL" | jq -c --arg u $u '{uid: $u} + (.ambientes.REAL | {conector, conta, pode_enviar, codigo})'; done
#   1450 PNT 4582351, 35 PNT 5094181, 5725 FLEXSCAN D-4582351
curl -s 127.0.0.1:9092/saude | jq -c '.ambientes.SIMULADOR.flexscan | {logado, webhook_cadastrado, assinatura: .webhook_assinatura.modo}'
#   logado true, webhook_cadastrado true, assinatura observa (a 1ª etapa do HMAC continua)
```

**4.2 A habilitação do 5725 no SIMULADOR** (só para registro; a F4 não depende dela):
```bash
sudo /opt/kalman-ordens/kalman-ordens usuario listar | grep 'uid=5725 '
#   uid=5725 ambiente=SIMULADOR habilitado=true posicao_max=… qtd_max=… conectores=…
#   (com o qtd_max no POST, os dois limites do uid não valem)
```

**4.3 A F4 em funcionamento** é a E5 (o Kalman com 2 contratos no SIMULADOR Flexscan), depois desta
instalação, num pregão. O que olhar lá: `ENTRADA_EXECUTADA qtd_total=2`, `PROTEGIDA qtd=2` e, num parcial,
o `PUT` da stop com `qtty` e a consulta mostrando a `quantity` nova (o SIM-2); nenhum
`PROTECAO_QTD_DIVERGENTE`.

## 5. Depois (eu)

- o `instalado-migracoes.sh 4838edb5026f` (sem migração nova);
- a tag `instalado/AAAA-MM-DD-4838edb5026f`, o ESTADO e a memória;
- o aviso ao CC do Kalman (kalmanwin-8d): a F4 do lado dele pode começar no SIMULADOR Flexscan;
- **sem merge no `main` ainda:** a `f4-qtd-n` está sobre a `hmac-webhook`, que só entra no `main` depois
  da 2ª etapa do HMAC (o REAL). As duas entram juntas, por decisão do George.

## 6. O vigia

Sem mudança: o `vigia-stop` continua observando as stops do PnT.

## 7. Como voltar

**U5**: o `service.env` e o binário de antes, e o restart.
```bash
sudo cp -a /etc/kalman-ordens/service.env.antes-f4 /etc/kalman-ordens/service.env
sudo install -o root -g root -m 755 /opt/kalman-ordens/kalman-ordens.c73fcccd543f /opt/kalman-ordens/kalman-ordens
sudo systemctl restart kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # c73fcccd543f
```
Antes de voltar, o Kalman precisa parar de mandar `qtd_max`: o binário antigo recusa o campo com
`CAMPO_INVALIDO`, e todas as entradas do Kalman seriam recusadas.

## 8. Os comandos com sudo

| | o quê | seção |
|---|---|---|
| U1 | cópia do binário de hoje (`kalman-ordens.c73fcccd543f`) | §2 |
| U2 | cópia do `service.env` (`service.env.antes-f4`) | §2 |
| U3 | tirar as 5 `REAL_LIMITE_*` e conferir (diff filtrado, contagem, permissões) | §3 |
| U4 | instalar o binário e reiniciar | §3 |
| U5 | a volta (só se preciso) | §7 |

Mais dois `sudo` só de leitura: no §1 (os nomes das `REAL_LIMITE_*`) e no §4.2 (a habilitação do 5725).

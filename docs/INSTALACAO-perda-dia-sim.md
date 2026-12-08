# A perda do dia desligada no SIMULADOR na .53 (`LIMITE_PERDA_DIA_PTS`, 0 = desligada)

Preparado em 08/12. **Data a combinar, depois das 14:30, com o ok do George.** O George lê antes de
rodar. Os comandos com `sudo` são do George e estão numerados de **U1** a **U5**; a lista está no §8.

- **Branch:** `perda-dia-sim` (worktree `../kalman-ordens-perda`), a partir do `main` (`a823c8c`), cujo
  código é o instalado (`4838edb5026f`, F4 + 1ª etapa do HMAC). SPEC: `docs/SPEC-TECNICA-PERDA-DIA-SIM.md`.
- **Binário:** `cf5fe7400332` e sha256 `5b8fc9d1ba12d27a06200dc53895e692dd29e82561f4844f85e5c901060a7282` (`dist/kalman-ordens` da worktree, `scripts/build.sh`).
  Suíte completa: `**rc=0, todos os pacotes ok, com -race e MariaDB; internal/cenario 1104 s, 172 roteiros** (`var/suite-perda-20261208-143126.log`, 08/12 14:31–14:52, em `f1f528e`). O `cf5fe74` (o do binário) só muda este documento em relação ao `f1f528e`, e o commit seguinte só preenche hash e sha256`. Sem migração nova.
- **Pré-requisitos:**
  1. **Todo uid com ordens no SIMULADOR tem limite diário no Kalman > 0** (decisão do George, 08/12,
     opção b): depois desta versão, o único controle de perda do SIMULADOR é o disjuntor D11 do Kalman,
     por uid. A conferência é passo obrigatório do §1, antes do restart, e barra a instalação. No
     Kalman (kalmanwin-8d, 08/12): `KCVlrLimiteDia` vazio = R$ 1.000 (o padrão D11), **0 = sem
     disjuntor** (o "sem limite" da tela), > 0 = o valor em R$ (realizado + aberto, por uid, já com N
     contratos). Em 08/12 14:4x: 1450 R$ 250 e 5725 R$ 2.500, PASSA. A trava na tela (com o envio ligado
     e limite 0, o Kalman não pede a entrada) fica para uma próxima versão do Kalman.
  2. A suíte completa (`-race`, memória e MariaDB) com `FIM rc=0` no commit do binário. Ela roda fora de
     08:30–14:30.
- **Quando:** depois da zeragem (14:30), com o REAL sem posição e o Kalman sem abrir entradas. É um
  restart. Dentro da janela da GAMMAQ2 (até 17:55), ela cai por ~2 s e loga de novo. A Flexscan precisa
  estar dentro da agenda dela (até 18:30), para o cadastro do webhook ser conferido na subida.
- **Duração:** uns 10 minutos.

## 0. O que entra

| o quê | SIMULADOR | REAL |
|---|---|---|
| **`LIMITE_PERDA_DIA_PTS` ≤ 0 = desligada, padrão 1500 → 0** | sem a chave no env: nem o tick nem a entrada conferem a perda do dia; sem `PARADA` automática por perda e sem recusa `PERDA_DIARIA`. Com a chave > 0, tudo como hoje (pontos × contratos da instância) | nada muda (sem a perda do dia desde a v1.36, D7) |

- **Fica como está:** a parada manual (`parar`/`zerar`/`retomar`, `POST /parada`), o
  `limites.resultado_dia_pts` do /saude (só informativo) e os outros limites do SIMULADOR (posição 200,
  qtd, ritmo, entradas do dia, as 50 recusas → parada).
- Sem mudança no contrato com o Kalman, sem migração, sem mudança na unidade, nenhuma chave nova.
- **O env (U3):** se o `service.env` tiver uma linha ativa `LIMITE_PERDA_DIA_PTS=`, o padrão novo não
  vale. Ela sai no U3, com a cópia do env no U2.
- **A parada gravada às 10:38:52 de 08/12** (`perda do dia -100730 pts`) fica gravada sem dia: atravessa
  o restart. Ela sai com o `retomar` do SIMULADOR **depois** do restart (§4.2). Com o binário novo e sem a
  chave, o tick não a reativa. Se o George já rodou o `retomar` de 09/12 antes das 09:00 e o SIMULADOR
  está sem parada, o §4.2 só confere.

### 0.1 Quem é afetado

| quem | durante | depois |
|---|---|---|
| **kalman-ordens** (SIMULADOR e REAL) | um restart (U4), de segundos; o relogin das credenciais da Flexscan (e da GAMMAQ2, até 17:55); no SIMULADOR, a rotação do secret do HMAC (como em toda partida desde 30/11) | o do §0 |
| **O Kalman** | nada (sem posição, sem efeito) | no SIMULADOR, o disjuntor do Kalman por uid é o único controle de perda, como no REAL |
| **Principal, telas e o vigia-stop** | não reiniciam (o vigia avisa por segundos que o serviço não responde) | nada muda |

### 0.2 A suíte e o binário (eu, fora de 08:30–14:30)

```bash
cd /home/gammaquant/kalman-ordens-perda && git status --short      # vazio (árvore limpa)
setsid nohup bash -c 'cd /home/gammaquant/kalman-ordens-perda && nice -n 19 scripts/teste-completo.sh; echo "FIM rc=$?"' \
  > /home/gammaquant/kalman-ordens/var/suite-perda-$(date +%Y%m%d-%H%M%S).log 2>&1 < /dev/null &
# depois do FIM rc=0:
scripts/build.sh && sha256sum dist/kalman-ordens && dist/kalman-ordens versao
```

### 0.3 A volta

O binário de hoje (`kalman-ordens.4838edb5026f`, guardado no U1) e o `service.env` de antes (U2), com
restart (§7). Sem banco.

## 1. Antes (sem mudar nada)

```bash
date; /opt/kalman-ordens/kalman-ordens versao               # 4838edb5026f (a F4)
sha256sum /home/gammaquant/kalman-ordens-perda/dist/kalman-ordens   # 5b8fc9d1ba12d27a06200dc53895e692dd29e82561f4844f85e5c901060a7282
/home/gammaquant/kalman-ordens-perda/dist/kalman-ordens versao        # cf5fe7400332
curl -s 127.0.0.1:9092/saude | jq -c '{versao, ambientes_permitidos, criticos: .alertas_criticos,
  pos: [.ambientes[] | .posicao], div: [.ambientes[] | .divergente], vivas: [.ambientes[] | .ordens_vivas],
  parada_sim: .ambientes.SIMULADOR.parada, parada_real: .ambientes.REAL.parada}'
#   posições 0; divergente false; criticos {}; vivas null; parada_real null;
#   parada_sim = a de 08/12 (BLOQUEAR auto "perda do dia -100730 pts") ou null, se o retomar de 09/12 já rodou
sudo grep -nE '^[[:space:]]*#?[[:space:]]*LIMITE_PERDA_DIA_PTS' /etc/kalman-ordens/service.env | sed -E 's/^([^=]*(SENHA|SEGREDO|TOKEN|CHAVE|KEY|USUARIO|DSN)[^=]*=).*/\1(oculto)/I'
#   as linhas da chave, ativas e comentadas (o valor não é segredo). Anote se há uma ATIVA
#   (sem "#" na frente): é ela que o U3 tira. Sem linha ativa, o U3 só confere.
```
Se houver posição, ordem viva, crítico, DIVERGENTE ou parada no REAL, pare e me chame.

**A conferência dos limites do Kalman (obrigatória, só leitura).** Critério: todo uid com ordens no
SIMULADOR (ligado alguma vez, em `kalmanativacaolog` com `KALTxtAmbiente='SIMULADOR'` e
`KALIndLigado=1`, ou com operação de ordens, em `kalmanoperacao` com `KOTxtAmbiente='SIMULADOR'` e
`KOTxtEstado` não nulo) tem `KCVlrLimiteDia` vazio (R$ 1.000) ou > 0 na `kalmanconfig`. Limite 0 ou uid
sem linha barra. O script é do CC do Kalman, fica na .53 (fora dos repositórios) e lê as credenciais do
`/etc/kalman/service.env` sem imprimi-las; a consulta SQL está nele.
```bash
systemd-run --user --quiet --wait --pipe -p MemoryMax=2G nice -n 19 python3 /var/lib/kalman/perda-dia-sim/conferir_limites_sim.py; echo "rc=$?"
#   uma linha por uid ("uid N: R$ … -> ok") e, no fim, "… PASSA" com rc=0
#   "BARRA (n)" com rc=1: PARE. Corrija o limite do uid na tela de limites do Kalman e rode de novo
#   rc=2 (erro de leitura): PARE e chame o CC do Kalman
```
Sem `PASSA` com rc=0, a instalação não segue.

## 2. Guardar o que está instalado

**U1**: o binário de hoje.
```bash
sudo cp -a /opt/kalman-ordens/kalman-ordens /opt/kalman-ordens/kalman-ordens.4838edb5026f
```

**U2**: o `service.env` de agora (com as permissões).
```bash
sudo cp -a /etc/kalman-ordens/service.env /etc/kalman-ordens/service.env.antes-perda-dia
```

## 3. Instalar

**U3**: tirar a linha ativa `LIMITE_PERDA_DIA_PTS=` (as comentadas ficam). Sem linha ativa no §1, pule o
`sed` e rode só a conferência.
```bash
sudo sed -i -E '/^[[:space:]]*LIMITE_PERDA_DIA_PTS=/d' /etc/kalman-ordens/service.env
sudo diff /etc/kalman-ordens/service.env.antes-perda-dia /etc/kalman-ordens/service.env | sed -E 's/^([^=]*(SENHA|SEGREDO|TOKEN|CHAVE|KEY|USUARIO|DSN)[^=]*=).*/\1(oculto)/I'
#   com linha ativa: só 1 linha "<" (a LIMITE_PERDA_DIA_PTS), nenhuma ">"; sem linha ativa: vazio
sudo grep -cE '^[[:space:]]*LIMITE_PERDA_DIA_PTS=' /etc/kalman-ordens/service.env      # 0
sudo stat -c '%a %U:%G' /etc/kalman-ordens/service.env.antes-perda-dia /etc/kalman-ordens/service.env
#   as mesmas permissões e o mesmo dono nos dois (640 root:kalman-ordens)
```
(Na F4, o George trocou o `sed -i` por uma reescrita em python, com o mesmo resultado; vale de novo. O
que conta é o diff, a contagem e as permissões.)

**U4**: o binário e o restart.
```bash
sudo install -o root -g root -m 755 /home/gammaquant/kalman-ordens-perda/dist/kalman-ordens /opt/kalman-ordens/kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # cf5fe7400332
sudo systemctl restart kalman-ordens
```

Sem sudo, ~20 s depois:
```bash
sleep 20; systemctl is-active kalman-ordens                  # active
systemctl show kalman-ordens -p NRestarts | cat              # NRestarts=0
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -E 'subindo|no ar|migra|flexscan: login|login recusado|concilia|AVISO|DIVERGENTE|PARADA|ERROR' | cut -c1-220
#   "subindo" e "no ar" com cf5fe7400332; "migrações: nenhuma pendente"; os logins de partida OK; as
#   conciliações com 0 divergência e posição 0; nenhum DIVERGENTE nem ERROR. A parada gravada do
#   SIMULADOR pode aparecer como restaurada; nenhuma PARADA nova
curl -s 127.0.0.1:9092/saude | jq -c '{versao, criticos: .alertas_criticos, pos: [.ambientes[] | .posicao], parada_sim: .ambientes.SIMULADOR.parada}'
#   versao cf5fe7400332, criticos {}, posições 0; parada_sim a mesma do §1 (o restart não a tira)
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

**4.2 O `retomar` do SIMULADOR** (sem sudo; é um POST no 127.0.0.1). Só se o `parada_sim` do §3 não for
null:
```bash
/opt/kalman-ordens/kalman-ordens retomar -ambiente SIMULADOR -motivo "perda do dia desligada (SPEC-TECNICA-PERDA-DIA-SIM)"
sleep 10
curl -s 127.0.0.1:9092/saude | jq -c '{sim: .ambientes.SIMULADOR | {parada, resultado: .limites.resultado_dia_pts}, real: .ambientes.REAL.parada}'
#   sim.parada null e continua null depois de 10 s (no binário antigo, o tick a reativava no
#   segundo seguinte); o resultado_dia_pts aparece, só informativo; real null
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -E 'PARADA|perda do dia' | cut -c1-220
#   a retomada; nenhuma PARADA nova
```
Se a parada voltar, a chave continua ativa em algum lugar (o U3 não pegou a linha, ou o binário não é o
`cf5fe7400332`): **não** rode o `retomar` em laço; me chame.

**4.3 Em funcionamento**, num pregão: o Kalman com N contratos no SIMULADOR, sem `PARADA` por perda do
dia e sem `PERDA_DIARIA`, com o disjuntor do Kalman por uid valendo.

## 5. Depois (eu)

- o `instalado-migracoes.sh cf5fe7400332` (sem migração nova);
- a tag `instalado/AAAA-MM-DD-cf5fe7400332`, o ESTADO e a memória;
- o **merge da `perda-dia-sim` no `main`** (`--no-ff`, a regra de 07/12: tudo sai do `main`), com o
  código do `main` idêntico ao instalado;
- o aviso ao CC do Kalman (kalmanwin-8d).

## 6. O vigia

Sem mudança: o `vigia-stop` continua observando as stops do PnT.

## 7. Como voltar

**U5**: o `service.env` e o binário de antes, e o restart.
```bash
sudo cp -a /etc/kalman-ordens/service.env.antes-perda-dia /etc/kalman-ordens/service.env
sudo install -o root -g root -m 755 /opt/kalman-ordens/kalman-ordens.4838edb5026f /opt/kalman-ordens/kalman-ordens
sudo systemctl restart kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # 4838edb5026f
```
Com a volta, a perda do dia do SIMULADOR religa (1500 pts × contratos, ou o valor da linha do env), e
o resultado do dia já realizado pode parar a instância de novo no primeiro tick. Sem mudança no Kalman.

## 8. Os comandos com sudo

| | o quê | seção |
|---|---|---|
| U1 | cópia do binário de hoje (`kalman-ordens.4838edb5026f`) | §2 |
| U2 | cópia do `service.env` (`service.env.antes-perda-dia`) | §2 |
| U3 | tirar a linha ativa `LIMITE_PERDA_DIA_PTS=` (se houver) e conferir (diff filtrado, contagem, permissões) | §3 |
| U4 | instalar o binário e reiniciar | §3 |
| U5 | a volta (só se preciso) | §7 |

Mais um `sudo` só de leitura: no §1 (as linhas da `LIMITE_PERDA_DIA_PTS`). O `retomar` do §4.2 não usa
sudo.

# v1.36.6 na .53: o DELETE recusado com 403 "Finalizado"

Preparado em 30/11 para 01/12; **instalada em 30/11 14:06** (§9). O George lê antes de rodar. Os comandos com `sudo`
são do George e estão numerados de **U1** a **U4**; a lista está no §8.

- **Branch:** `v1.36.6` (worktree `../kalman-ordens-v1366`), a partir do `main` (`cb4c60c`). Desde a
  v1.36.5 (`instalado/v1.36.5`), o `main` só mudou docs e o `scripts/latencia.py`: o binário é a
  v1.36.5 mais esta correção.
- **Binário:** `a3d0f462db48`, sha256 `6b7f819ceac346ea3f6eff992d85b9b1003f76ce8eff37e7a9877c78481c6bf1` (`dist/kalman-ordens` da worktree, `scripts/build.sh`).
  Feito em 30/11 depois da suíte (o commit deste roteiro só muda docs).
- **Testes:** a suíte completa (`-race`, memória e MariaDB) em `a3d0f46`: **FIM rc=0**, 30/11 13:38:53–13:58:32,
  nenhum FAIL (`var/suite1366-20261130-agora.log`). Rodou no pregão por exceção do George (REAL com
  posição 0, só o 5725 ligado e parado pelo disjuntor), com `nice -n 19`.
  O roteiro 146 c) passou e, sem a mudança, reprova (sai o POST `KM-S` de 1).
- **Quando:** 01/12 **depois da zeragem (14:30)**, com o REAL sem posição e o Kalman sem abrir entradas.
  É um restart. Dentro da janela da GAMMAQ2 (até 17:55), ela cai por ~2 s e loga de novo.
- **Duração:** de 5 a 10 minutos.

## 0. O que entra

Duas linhas de código. **A principal** (`internal/flexscan/ponte.go`, `finalizadaNoTexto`): o `DELETE` recusado com
**403** e o texto "order cannot be canceled because it is in the state: Finalizado" passa a dizer que
a stop executou, como o 400. A BTG REAL (a 234957, 30/11) e o simulador (a 234339, 28/10) respondem
403; o código só reconhecia o 400 da documentação.

- **O efeito só aparece num caso:** a operação **furada** e a consulta logo depois do `DELETE` ainda
  **sem o fill**. Antes, o 35=9 ia sem o 39=2 e o furado mandava a 1031: uma compra (ou venda) a mais
  quando o fill da stop aparecesse. Agora: `CANCEL_STOP_REJEITADO` e `AGUARDANDO_STOP`, sem a 1031
  (o D2 da v1.36.5).
- **O `foraDoHorario` (o mesmo arquivo, George, 30/11):** a recusa de um `DELETE`/`PUT` com o texto de
  horário ("trading hours", "horário", "market closed") é reconhecida com **qualquer 4xx**, não só o 400
  (o status real nunca foi visto). O efeito é só o texto do 35=9: `[flexscan] FORA_DO_HORARIO: ...` em
  vez de `[flexscan 403] ...`. Teste: `internal/flexscan/recusa_test.go`, conferido ao contrário. O 403
  no POST continua dando o `FLEXSCAN_PERMISSAO`.
- **Fora desses casos, nada muda.** A 234957 de 30/11 (sem furo, a consulta já com o fill) segue igual.
- **Contrato com o Kalman: sem mudança.** Nenhum alerta novo; sem chaves novas, sem migração, sem
  mudança na unidade, no `service.env` ou em `deploy/`.

### 0.1 Quem é afetado

| quem | durante | depois |
|---|---|---|
| **kalman-ordens** (SIMULADOR e REAL) | um restart (U3), de segundos; o relogin das duas credenciais da Flexscan (e da GAMMAQ2, até 17:55) | o do §0: só o furo com o 403 "Finalizado" |
| **O Kalman** | nada (sem posição, sem efeito) | nada muda |
| **Principal, telas e o vigia-stop** | não reiniciam (o vigia avisa por segundos que o serviço não responde) | nada muda |

### 0.2 A volta

Só o binário: `kalman-ordens.7a0e7f419bf2`, guardado no U1, e restart (§7). Sem banco, sem env.

## 1. Antes (sem mudar nada)

```bash
date; /opt/kalman-ordens/kalman-ordens versao               # 7a0e7f419bf2 (a v1.36.5)
sha256sum /home/gammaquant/kalman-ordens-v1366/dist/kalman-ordens   # 6b7f819ceac346ea3f6eff992d85b9b1003f76ce8eff37e7a9877c78481c6bf1
/home/gammaquant/kalman-ordens-v1366/dist/kalman-ordens versao        # a3d0f462db48
curl -s 127.0.0.1:9092/saude | jq -c '{versao, ambientes_permitidos, criticos: .alertas_criticos,
  pos: [.ambientes[] | .posicao], div: [.ambientes[] | .divergente], vivas: [.ambientes[] | .ordens_vivas]}'
#   posições 0; divergente false; criticos {}; vivas null
```
Se houver posição, ordem viva, crítico ou DIVERGENTE, pare e me chame.

## 2. Guardar o que está instalado

**U1**: o binário da v1.36.5.
```bash
sudo cp -a /opt/kalman-ordens/kalman-ordens /opt/kalman-ordens/kalman-ordens.7a0e7f419bf2
```

## 3. Instalar

**U2**: o binário.
```bash
sudo install -o root -g root -m 755 /home/gammaquant/kalman-ordens-v1366/dist/kalman-ordens /opt/kalman-ordens/kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # a3d0f462db48
```

**U3**: o restart.
```bash
sudo systemctl restart kalman-ordens
```

Sem sudo, ~20 s depois:
```bash
sleep 20; systemctl is-active kalman-ordens                  # active
systemctl show kalman-ordens -p NRestarts | cat              # NRestarts=0
journalctl -u kalman-ordens --since '-1min' --no-pager | grep -E 'subindo|no ar|migra|flexscan: login|login recusado|concilia|DIVERGENTE|PARADA|ERROR' | cut -c1-220
#   "subindo" e "no ar" com a3d0f462db48; "migrações: nenhuma pendente"; os logins de partida OK
#   (flx_gammaquant e btg_gammaquant, nenhum "login recusado"); as conciliações com 0 divergência e
#   posição 0; nenhum DIVERGENTE, PARADA ou ERROR
curl -s 127.0.0.1:9092/saude | jq -c '{versao, ambientes_permitidos, criticos: .alertas_criticos}'
#   versao a3d0f462db48, os mesmos ambientes de antes, criticos {}
curl -s 127.0.0.1:9092/saude | jq -c '.ambientes.REAL | {sessao_logada, posicao, divergente, parada, canais: (.canais|map_values(.estado))}'
#   sessao_logada true (só até 17:55); posicao 0; divergente false; parada null
for u in 1450 35 5725; do curl -s "127.0.0.1:9092/usuarios/$u/destino?ambiente=REAL" | jq -c --arg u $u '{uid: $u} + (.ambientes.REAL | {conector, conta, pode_enviar, codigo})'; done
#   1450 PNT 4582351, 35 PNT 5094181, 5725 FLEXSCAN D-4582351
```
**No Telegram:** só as `CONCILIACAO` da partida e o aviso do vigia. Nenhum CRITICO.

**Atenção ao login REAL da Flexscan:** se vier "login recusado" ou "User password blocked", **não
reinicie de novo**: siga o ESTADO-2026-11-23 §7.1 e me chame.

## 4. Conferir (o caso de verdade)

O roteiro 146 c) prova a correção com a Flexscan falsa. No REAL, o caso é raro (furo, a stop
executada e a consulta atrasada). Quando acontecer, depois de um `DELETE 403 ... Finalizado` no
tráfego: um `CANCEL_STOP_REJEITADO` e o `SAIDA_EXECUTADA` da **stop** (`STOP_SERVIDOR`), sem nenhuma
`KM-S` e sem DIVERGENTE.
```bash
H=$(date +%F)T
curl -s "127.0.0.1:9092/flexscan/trafego?ambiente=REAL&corretora=BTG&limite=500" | jq -r --arg h "${H}09:00" '.mensagens[] | select(.em >= $h) | select(.status_http == 403) | "\(.em) \(.tipo) \(.status_http) \(.resumo)"'
journalctl -u kalman-ordens --since today --no-pager | grep -E 'CANCEL_STOP_REJEITADO|STOP_FURADO|DIVERGENTE' | cut -c1-260
```

## 5. Depois (eu)

- o `instalado-migracoes.sh a3d0f462db48` (sem migração nova);
- com o ok do George: o merge da `v1.36.6` no `main`, a tag `instalado/v1.36.6` e o push;
- trazer a correção para a `hmac-webhook` (merge do `main`), antes da 1ª etapa dela;
- a memória e o ESTADO.

## 6. O vigia

Sem mudança: o `vigia-stop` continua observando as stops do PnT.

## 7. Como voltar

**U4**: só o binário.
```bash
sudo install -o root -g root -m 755 /opt/kalman-ordens/kalman-ordens.7a0e7f419bf2 /opt/kalman-ordens/kalman-ordens
sudo systemctl restart kalman-ordens
/opt/kalman-ordens/kalman-ordens versao                      # 7a0e7f419bf2
```
Também é um login REAL da Flexscan (o aviso do §3 vale).

## 8. Os comandos com sudo, em ordem

| nº | § | o que faz | muda algo? |
|---|---|---|---|
| U1 | 2 | guarda o binário da v1.36.5 (`kalman-ordens.7a0e7f419bf2`) | grava a cópia |
| U2 | 3 | instala o binário | **troca o binário** |
| U3 | 3 | restart | **reinicia o serviço** |
| U4 | 7 | volta ao binário da v1.36.5 e restart | só se precisar |

## 9. Resultado

**Instalada em 30/11 às 14:06** pelo George (U1–U3; um dia antes do planejado, depois da zeragem,
com a suíte rc=0 da manhã). U4 não foi preciso.

- `versao` `a3d0f462db48`; `NRestarts=0`; migrações: nenhuma pendente.
- Logins da Flexscan `btg_gammaquant` e `flx_gammaquant` OK; conciliações 0/0; `criticos {}`.
- REAL: sessão logada, canais `NO_AR`, webhook cadastrado, posição 0.
- Destinos REAL: 1450 PNT ok, 5725 FLEXSCAN ok, 35 `REAL_REVOGADO` (como antes).
- O §4 (o caso de verdade, furo com o 403 "Finalizado") fica para quando acontecer.
- Volta guardada: `/opt/kalman-ordens/kalman-ordens.7a0e7f419bf2` (U1).

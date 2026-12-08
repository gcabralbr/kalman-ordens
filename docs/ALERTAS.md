# Catálogo de alertas e códigos de recusa

Fonte única. Roteiros (`alerta CODIGO`), Telegram e gestor usam estes códigos.
**Textos só em ASCII** (SPEC v1.4 L1): o `texto` dos alertas, o `motivo` das recusas e os textos
dos eventos saem sem acento nem símbolo fora do ASCII (o Kalman grava em latin1).
Todo alerta sai no Telegram (direto ou pelo `ALERTA_WEBHOOK_URL`, com o texto `[<ALERTA_SERVIDOR> kalman-ordens] ...`) e como evento `ALERTA` (`{"codigo": ..., "texto": ..., "operacao_id": ...}`).
**Crítico** = repete a cada 30 s (`ALERTA_REPETICAO_S`) nos primeiros 2 min (`ALERTA_REPETICAO_CURTA_S`)
e depois a cada 5 min (`ALERTA_REPETICAO_LONGA_S`), até a condição se resolver (v1.15), com
`(continua desde HH:MM:SS)` no fim do texto (a hora da emissão; v1.32 §4); a resolução
gera um alerta `RESOLVIDO` com o código original no texto (`RESOLVIDO: FONTE_DEGRADADA`; com chave
própria, `RESOLVIDO: SEM_PROTECAO: <chave>`).
**Uma vez** (v1.36, SPEC-TECNICA-v1.36-CONTA-LIVRE §3.3): não crítico, mas guardado pela chave como um
crítico: sai uma vez só, não repete, fica em `/saude` `alertas_criticos` enquanto aberto e gera o
`RESOLVIDO` quando a condição acaba. Hoje só o `REAL_CADASTRO_INUTILIZAVEL`. O estado fica em memória:
depois de um restart, uma condição que continua sai mais uma vez.

**No REAL, sem limites de negócio** (v1.36 §2, D7): os `REAL_LIMITE_*` não valem e não são exigidos
(no env, são ignorados com aviso na partida). No REAL não saem `QTD_MAXIMA`, `POSICAO_MAXIMA`,
`INTERVALO_MINIMO`, `ENTRADAS_POR_MINUTO`, `ENTRADAS_POR_DIA`, `ENTRADAS_POR_MINUTO_UID`,
`INTERVALO_MINIMO_UID`, `PERDA_DIARIA` (nem a Parada automática por perda) e `BOOK_DESCOLADO`. Ficam o
`ORDENS_POR_MINUTO` (`LIMITE_MENSAGENS_MIN`), a Parada das 50 recusas e o `UID_COM_OPERACAO_ABERTA`.
O SIMULADOR continua com todos, menos a perda do dia, que vem desligada (`LIMITE_PERDA_DIA_PTS` ≤ 0, o
padrão; SPEC-TECNICA-PERDA-DIA-SIM) e só vale com a chave > 0 no env.

## Alertas

| Código | Significado | Crítico |
|---|---|---|
| `SESSAO_CAIU` | sessão FIX caiu | não |
| `SESSAO_VOLTOU` | sessão FIX logou de novo após uma queda | não |
| `SESSAO_REJEITOU_MENSAGEM` | o serviço enviou 35=3 (a biblioteca descartou uma mensagem do PnT); dispara mass status | sim |
| `MENSAGEM_ILEGIVEL` | a biblioteca descartou em silêncio bytes do PnT que não conseguiu ler (ex.: BodyLength errado); dispara mass status | sim |
| `SESSAO_PRESA_NO_PNT` | o PnT recusa o logon há `SESSAO_PRESA_ALERTA_S` (60 s) por ainda segurar a sessão anterior ("already logged on", depois de uma queda abrupta; na HML, ~3,5 min); a camada PnT tenta de novo com espera crescente; a 1014 continua protegendo a posição no PnT; resolvido no logon (v1.3 D1) | sim |
| `FIX_STORE_ILEGIVEL` | o reenvio pedido pelo PnT (ResendRequest) não conseguiu ler o store FIX; a camada PnT derrubou a sessão, reparou o store e reconecta com espera crescente; resolvido no logon seguinte (v1.3 B1) | sim |
| `PROTECAO_EM_ERRO` | 1014 em estado de erro (39=7) sem reativação em `ESPERA_ERRO_S`: cancelada e recriada sob o limite da P8; leva o texto 58; resolvido quando a recriada é aceita | sim |
| `PROTECAO_EM_ERRO_PRESA` | 1014 em erro, cancel rejeitado e o mass status mostra que ela continua viva em 39=7: não é recriada nem a posição zerada (pode reativar pelo 20856); entradas bloqueadas, decisão humana; resolvido quando ela sai do erro | sim |
| `SAIDA_EM_ERRO` | saída em estado de erro (39=7) sem reativação: cancelada, a saída segue com o próximo repreço; leva o texto 58 | sim |
| `PNT_BOLSA_INDISPONIVEL` | disjuntor de bolsa indisponível (SPEC v1.10 §9): rejeição do PnT com texto de `DISJUNTOR_TEXTOS` ("Exchange is offline"), ou `DISJUNTOR_REJEICOES` rejeições iguais em `DISJUNTOR_JANELA_S`; entradas recusadas, saídas e 1014 em sonda a cada `DISJUNTOR_SONDA_S`; resolve no primeiro aceite ou execução limpos | sim |
| `ENTRADA_EM_ERRO` | entrada em estado de erro (39=7) sem reativação: cancelada; leva o texto 58 | não |
| `BANCO_QUARENTENA` | (v1.13) linha do lote recusada pelo banco por erro de dado (1406, 1366, 1264, 1292, 1048, 1452): foi para a `kalmanordemquarentena` e o resto do lote gravou; o serviço segue. Na subida com linha pendente: PARADA (BLOQUEAR, origem QUARENTENA). Resolve no `POST /retomar` depois de `kalman-ordens quarentena resolver` | sim |
| `PROTECAO_RESERVA_REPLACES` | (v1.13) a 1014 chegou a `REPLACES_1014_MAX − REPLACES_1014_RESERVA` replaces (MaxReplaces 20771 do PnT, padrão 100): ajustes do stop recusados daqui em diante (`PROTECAO_LIMITE_REPLACES`); o trailing segue pelo TRSP do gestor (saída por replace, na reserva) | não |
| `FONTE_DEGRADADA` | (v1.14) fonte de preço ruim por mais de `FONTE_DEGRADADA_S` (30) dentro de `FONTE_JANELA` (09:00-18:25) **em dia de pregão** (seg–sex, fora dos feriados de `FERIADOS_ARQ`; 24/10): sem resposta, `{}` (no pnt-md-hml: book degenerado ou atraso acima da base), 404/400; em negociação, sem bid nem ask, book cruzado (bid > ask) ou preço mais velho que `PRECO_IDADE_MAX_S`; leilão com preço não conta; mercado travado não conta (é `MERCADO_TRAVADO`, v1.17). Motivo da própria fonte com `PRECOS_SAUDE_URL` (o `/saude` do pnt-md-hml). No `/saude`: `fonte`. Resolve quando a fonte volta ou a janela fecha | sim |
| `MERCADO_TRAVADO` | (v1.17, 26/10) em negociação (`status84` 0), **bid = ask** ou **book de um lado só** (só ask: sem compradores; só bid: sem vendedores) por mais de `FONTE_DEGRADADA_S`, na mesma janela e só em dia de pregão; uma chave por fonte (`MERCADO_TRAVADO`, `MERCADO_TRAVADO:FLEXSCAN`). É o mercado parado no limite de oscilação (26/10: WIN em 177.215, −14,90%, só vendedores, a 9090 com bid = ask) — ou a fonte errada; o preço parado não conta como velho enquanto durar. Entradas recusadas (`MERCADO_TRAVADO`). O texto lista as posições daquela fonte: **posição no lado travado não sai** — nem o stop nem a saída executam até destravar (sem compradores, a comprada; sem vendedores, a vendida; com bid = ask a fonte não diz o lado). No `/saude`: `fonte.travado`, `travado_desde`, `travado_motivo`. Resolve quando o book volta aos dois lados ou a janela fecha | sim |
| `SAIDA_EM_LEILAO` | (v1.18, 26/10) saída enviada ou trocada com a fonte em leilão (`status84` ≠ 0): limite largo, `SAIDA_LEILAO_PCT` (10) % sobre o último negócio (venda abaixo, compra acima; nunca a mercado), porque o preco da fonte em leilão é o último negócio e não o teórico. Sem repreço durante o leilão; a saída por replace não é usada. Resolve quando o `status84` volta a 0 (repreço normal) ou a operação zera | sim |
| `TUNNEL_RECUSA_ENTRADA` | (v1.13) entrada recusada pelo PnT com "tunnel" no 58: na primeira recusa falsa, ligar `IGNORE_TUNNEL_ENTRADA` | não |
| `CONCILIACAO` | resultado da conciliação do logon (ordens KM, ignoradas, divergências, posição); o mass status vazio (35=j 380=101 "No orders found.") é só registrado (v1.3 E2) | não |
| `MASS_STATUS_REJEITADO` | mass status rejeitado por motivo diferente de 380=4; entradas bloqueadas | sim |
| `DESCONHECIDA` | ordem viva na tabela e ausente no mass status | não |
| `ORDEM_RECONSTITUIDA` | (SPEC v1.22 §1.1) a conciliação achou na corretora uma ordem KM sem linha no banco (a 1014 ou a saída saiu e o processo caiu antes da gravação) e a reconstituiu pela operação do ClOrdID; conferir | sim |
| `DIVERGENTE` | inconsistência de posição ou de ordem não resolvida; BLOQUEAR | sim |
| `SEM_CONFIRMACAO` | ordem em ENVIANDO sem nenhuma resposta do PnT em `PRAZO_CONFIRMACAO_S` | sim |
| `PENDENTE_39A` | ordem em 39=A por mais de 3 s | não |
| `RECUSA_PNT` | ordem, cancel ou replace rejeitado pelo PnT (35=8 39=8, 35=9, 35=3, 35=j). v1.19: 35=9 com 39=2 ("já executada") só alerta se o fill não chegar em `ESPERA_FILL_POS_RECUSA_S`; com o fill já aplicado, só registro. v1.36.2: o 35=9 do cancel da entrada que "já terminou" (39 em 2, 4, 8 ou C, ou 102=1) só alerta se o relatório final não chegar em `ESPERA_FILL_POS_RECUSA_S` (aí também pede o mass status). **A recusa da corretora não é alerta (D4):** o 39=4 da entrada com "changed to Error state ... is Rejected" (a margem de day trade na BTG) sai como `ENTRADA_ENCERRADA motivo=REJEITADA_CORRETORA` com o `texto`, sem Telegram; o admin vê em `recusas_corretora_hoje` na ficha (SPEC técnica v1.36.2). **v1.36.3 (SPEC técnica v1.36.3 §3):** o 35=9 sem pedido nosso pendente, com a operação em `AGUARDANDO_STOP` ou encerrada (o PnT repete o mesmo 35=9, até depois do fill), só fica registrado; o replace de saída (v1.11) ou o do ajuste com a saída esperando, recusado com a stop executando ("in time", 39 em B/2/4/8, a 1014 disparada ou terminada), sai como `CANCEL_STOP_REJEITADO` | não |
| `RECUSA_FLEXSCAN` | o mesmo do `RECUSA_PNT`, para as operações da Flexscan (v1.19; antes saíam como `RECUSA_PNT`) | não |
| `CANCEL_STOP_REJEITADO` | cancel da 1014 rejeitado (35=9): aguardando fills do stop. v1.19: com 39=2, só se o fill não chegar em `ESPERA_FILL_POS_RECUSA_S`. v1.36.3: também o replace de saída (v1.11) e o replace do ajuste com a saída esperando por ele, recusados com a stop executando; um por pedido (as repetições do 35=9 só ficam registradas). **v1.36.5 (D2):** também o cancel da 1014 *furada* recusado com 39=2 (a stop já executou; na Flexscan, o 400 "Finalizado"), sem a 1031; com 39=2 e sem o fill em `ESPERA_STOP_S`, o mass status confere uma vez antes da saída | não |
| `CANCEL_SEM_RESPOSTA` | cancel enviado sem 39=6 nem 39=4 em `ESPERA_STOP_S`, ou com 39=6 e sem o 39=4 em `ESPERA_ENCERRAMENTO_S` depois dele (v1.3 F2) | sim |
| `SEM_PROTECAO` | posição sem 1014 aceita por mais de 2 s | sim |
| `PROTECAO_REJEITADA` | 1014 rejeitada (1ª vez: nova tentativa; 2ª: zera a posição) | não |
| `PROTECAO_RECRIADA` | 1014 recriada com o mesmo gatilho e limite: cancelada/expirada pelo PnT sem pedido nosso (na hora), recriada rejeitada, ou invariante violada (posição ≠ 0 sem 1014 e sem saída viva por mais de 2 s) | sim |
| `PROTECAO_INSTAVEL` | 1014 falhou de novo depois de 2 recriações em menos de 30 s: a posição é zerada | sim |
| `PROTECAO_QTD_DIVERGENTE` | **F4 (E3)**, só na Flexscan: a edição (PUT) da stop aceita com uma quantidade diferente da pedida (o `qtty` ignorado). A stop é cancelada e recriada com a posição (`PROTECAO_RECRIADA` em seguida); na saída em curso, só o alerta | não |
| `STOP_FURADO` | a 1014 disparou no PnT (39=B com 20807>0) e nenhum fill chegou em `ESPERA_STOP_S` (v1.3 J2); reserva: último além do limite da 1014 por mais de `ESPERA_STOP_S` com posição. **v1.36.4, "(sem disparo)"** (op 234852, 24/11): no PnT, a 1014 aceita com o último além do gatilho por `STOP_SEM_DISPARO_TICKS` (1) e nenhum sinal de disparo (150=I, 39=B, fill) em `STOP_SEM_DISPARO_S` (2 s; o relógio não volta a zero se o preço voltar, volta com um gatilho novo); e a saída por replace cujo degrau não disparou em `SAIDA_REPLACE_TIMEOUT_S` (`SAIDA_REPLACE_DEGRAUS`, 1). O cancel da 1014 sem disparo recusado "in time" vai a `AGUARDANDO_STOP` (sem 1031); recusado por outro motivo, o cancel é repetido, sem 1031 com ela viva. Só no PnT. **v1.36.5 (D1):** na saída por replace, um fill parcial da 1014 disparada recomeça o relógio de `ESPERA_STOP_S`; o texto diz "o resto (N de M) não executou", e a 1031 sai só do que falta | sim |
| `SAIDA_ESGOTOU` | saída esgotou `MAX_REPRECO_SAIDA` e continua reapregoando | sim |
| `SAIDA_SEM_FILL` | o PnT recusou o replace da saída dizendo que a ordem já está terminal (35=9 com 39=2/4/8), não veio fill nem 39=4 em `ESPERA_FILL_POS_RECUSA_S` e o mass status não mostrou um estado coerente (a ordem viva ou ausente): a saída fica suspensa, decisão humana; resolve quando a ordem encerra ou a posição zera (v1.3 I1) | sim |
| `SAIDA_SEM_PRECO` | saída sem nenhum preço para calcular o limite | sim |
| `SAIDA_PRECO_DEGRADADO` | saída calculada com preço velho ou sem bid/ask | não |
| `FILL_ORDEM_ENCERRADA` | fill recebido em ordem já encerrada (aceito e contabilizado) | não |
| `ENTRADA_TARDIA` | fill de entrada depois de `ESPERA_ENCERRAMENTO_S`: 1014 + zeragem imediata | não |
| `SEM_POSICAO` | saída pedida sem posição real | não |
| `LADO_INCOMPATIVEL` | saída com o lado que aumentaria a posição (bug no gestor) | não |
| `DUPLICADA_DIFERENTE` | pedido com `operacao_id` já recebido e conteúdo diferente | não |
| `LIMITE` | limite de mensagens por minuto ou de entradas por dia atingido | não |
| `PARADA` | parada ativada (tela, cli ou auto), com modo e motivo | não |
| `RETOMADA` | parada retirada (sempre manual) | não |
| `ZERAGEM` | `HORA_ZERAGEM` com posição: ZERAR | não |
| `CONTRATO_VIGENTE` | o ticker do marketdata (contrato vigente) mudou: entradas novas vão no novo (v1.2 S1) | não |
| `SIMBOLO_DIVERGENTE_COM_POSICAO` | posição aberta num contrato que deixou de ser o vigente (por operação); a 1014 continua, a saída usa o símbolo da posição; resolve ao zerar ou se o ticker voltar | sim |
| `SIMBOLO_INVALIDO` | o ticker do marketdata não é um contrato de WIN: entrada recusada | não |
| `USUARIO_CONFIG` | configuração do usuário no GQ inutilizável na entrada: JSON inválido, sem `Robo`, uid sem linha em `acusuario`, corretora desconhecida ou o simulador do GQ, conta fora da regra do conector, `acusuario` ou habilitação ilegíveis | não |
| `CONTA_AMBIENTE` | trava da conta por ambiente (SPEC-AMBIENTES-v1 §4.1): no SIMULADOR, conta fora da lista de simulador do conector (`ORDENS_CONTAS_HML`, `FLEXSCAN_CONTAS_HML`); no REAL, conta de qualquer lista de simulador; por uid, resolvido na próxima entrada válida dele | sim |
| `AMBIENTE_NAO_PERMITIDO` | (SPEC-AMBIENTES-v1 §3) entrada REAL numa máquina sem o REAL em `AMBIENTES_PERMITIDOS` (o SIMULADOR fora dela é só recusa) | sim |
| `REAL_RECUSA_ESTADO` | (v1.35, §2.1) entrada REAL recusada pelo estado da aprovação (sem aprovação, bloqueado, revogado): a tela deveria ter desabilitado o "Enviar ordens"; uma vez por uid, estado e versão | não |
| `REAL_CADASTRO_INUTILIZAVEL` | (v1.36 §3) o cadastro do GQ (`usutxtconfigprd`) de um uid `APROVADO` não é atendido pelo sistema (ilegível, sem `Robo.Conector`, conector que a máquina não tem, corretora não atendida — pelo PnT só BTG —, conta vazia, inválida, de simulador ou fora do guarda-chuva Flexscan): entradas REAL recusadas; a posição aberta segue na conta da operação. **Uma vez** por uid, pelo verificador (só com a instância REAL); `RESOLVIDO` quando volta a ser usável ou o uid sai do APROVADO. Trocar a conta no GQ não gera alerta (D6). Substitui o `REAL_CONTA_DIVERGENTE` e o `REAL_CADASTRO_ILEGIVEL` da v1.35 | não |
| `UID_COM_OPERACAO_ABERTA` | (v1.36 §2) defeito: entrada REAL de um uid que já tem uma operação não final na instância REAL (qualquer módulo); uma vez por operação aberta | não |
| `AMBIENTE_PEDIDO_DIVERGENTE` | (SPEC-AMBIENTES-v1 §1.2) saída ou ajuste do stop com `ambiente` diferente do gravado na operação: executado no gravado (nunca recusa a saída); por operação | sim |
| `CONECTOR_FORA_COM_POSICAO` | (v1.28) o conector da operação está fora do ar há mais de `CONECTOR_FORA_TOLERANCIA_S` com posição ou ordem viva: a operação fica SUSPENSA; o texto traz corretora, conta, lado, quantidade, preço médio, a stop que segue valendo e a orientação de sair pela corretora (home broker, Profit, mesa); resolve na volta (vira `OPERACAO_SUSPENSA`) ou ao zerar | sim |
| `OPERACAO_SUSPENSA` | (v1.28) o conector voltou e a operação segue SUSPENSA: a conciliação sugere o caso (ex.: "stop cancelada fora sem fill: provável zeragem manual") e o admin confirma a posição na corretora (`kalman-ordens operacao confirmar`); resolve com ENCERRADA_FORA, RETOMADA ou ZERADA | sim |
| `BOLETA_REAL` | (v1.31) uma boleta do admin (`kalman-ordens boleta enviar`, modulo `BOLETA`) foi aceita no REAL: o admin (`por`), o lado, a quantidade, o contrato, o uid, a corretora, a conta e o motivo | não |
| `OPERACAO_DE_OUTRO_DIA` | (v1.32) a consulta (`GET /ordens/{id}`) de uma operação de outro dia, que não está na memória do serviço e não está final no banco: uma anomalia (a operação ficou aberta e o serviço não a acompanha mais). A resposta traz o retrato gravado com `acompanhada: false`; conferir à mão. Uma vez por operação em cada processo | não |
| `CONTA_ALTERADA_COM_POSICAO` | a conta/destino do usuário no GQ mudou com posição aberta; a posição segue pela conta gravada na entrada; resolve ao zerar ou se voltar | sim |
| `SAIDA_DIVERGENTE_NAO_EXECUTOU` | saída com ticker divergente não executou no timeout: não repete, decisão humana | sim |
| `SAIDA_BLOQUEADA_PRECO_ANTIGO` | saída com ticker divergente e último preço do símbolo certo com mais de 60 s: não enviada, 1014 fica | sim |
| `FIM_DIA_POSICAO` | conciliação diária: posição final do Kalman ≠ 0 | sim |
| `RESUMO_DIA` | resumo da conciliação diária (operações, contratos, PnL, recusas, alertas) | não |
| `VIRADA_COM_OPERACAO` | virada de dia com operação não encerrada | sim |
| `ERRO_INTERNO` | exceção no motor | sim |
| `RESOLVIDO` | um alerta crítico deixou de valer | não |
| `FLEXSCAN_LOGIN` | (SPEC-FLEXSCAN-v1) login na Flexscan falhou: sem resposta ou recusado (a ponte tenta a cada `FLEXSCAN_ESPERA_LOGIN_S`), ou erro definitivo (senha bloqueada/inválida/expirada, usuário inativo, MFA: não tenta sozinho); entradas da Flexscan recusadas (`SEM_SESSAO`); resolve no login. v1.32 §4: com mais de uma tentativa, o texto diz quantas e desde quando (`(N tentativas desde HH:MM:SS)`, atualizado a cada tentativa; as repetições saem com ele). Na tolerância da abertura (dia de pregão, do início da janela até `FLEXSCAN_TOLERANCIA_ABERTURA`, 08:45, sem ordem viva da Flexscan) a falha não definitiva não alerta: se resolver, vai para o `FLEXSCAN_ABERTURA`; se ainda falhar depois das 08:45, este crítico | sim |
| `FLEXSCAN_PERMISSAO` | (SPEC-FLEXSCAN-v1) 403 numa ordem da Flexscan (permissão do usuário de API) | sim |
| `FLEXSCAN_WEBHOOK_ATRASADO` | (SPEC v1.22 §2) nenhum webhook da ordem em `FLEXSCAN_WEBHOOK_ESPERA_S` (5) depois de um POST/PUT/DELETE nosso com 202 ou de uma mudança espontânea vista pela consulta periódica: uma falta; resolve com o próximo webhook (de qualquer ordem). v1.32: só na ponte com a URL de cadastro do webhook (`FLEXSCAN_WEBHOOK_URL`/`REAL_..._WEBHOOK_URL`); sem ela, a ponte não espera webhook | não |
| `FLEXSCAN_WEBHOOK_SEM_CHEGAR` | (SPEC v1.22 §2) 3 faltas seguidas de webhook: só a consulta segura as execuções; a conferência do cadastro roda na hora; resolve com o próximo webhook | sim |
| `FLEXSCAN_WEBHOOK_INVALIDO` | (SPEC-FLEXSCAN-v1) webhook com o segredo certo e corpo de forma desconhecida: gravado, respondido 200, consulta das vivas | não |
| `FLEXSCAN_WEBHOOK_AUSENTE` | (SPEC v1.21) a conferência do cadastro (`GET /webhooks`, na partida e a cada `FLEXSCAN_WEBHOOK_CONFERIR_MIN`) não achou a `FLEXSCAN_WEBHOOK_URL` com `order.all` e `algo.changed` (v1.21.1: somados entre os cadastros da URL; ausente ou incompleto): o serviço recadastra só os gatilhos que faltam (só a nossa, sem apagar outras) e diz no texto se o recadastro deu certo; só a consulta segura as execuções enquanto faltar; resolve na conferência que achar. v1.32 §4: o texto diz qual conferência foi (`conferencia depois do login das HH:MM:SS (reconexao)`, `conferencia da abertura`...). O cadastro ausente (sem nenhum dos gatilhos) na primeira conferência do dia que o acha, na tolerância da abertura, sem ordem viva, recadastrado e conferido completo, não alerta: vai para o `FLEXSCAN_ABERTURA` (a Flexscan limpa os webhooks por volta de 03:45). Um sumiço depois de conferido no dia, o incompleto e o recadastro que falha continuam críticos | sim |
| `FLEXSCAN_ABERTURA` | (SPEC v1.32 §4) a linha única da abertura da Flexscan, quando há o que contar e tudo se resolveu na tolerância (até `FLEXSCAN_TOLERANCIA_ABERTURA`): o login que logou depois de falhar (`logou 08:00:33 na 2a tentativa (a 1a, 08:00:03: login sem resposta ...)`) e o recadastro do webhook depois da limpeza noturna; sai depois da conferência que segue o login | não |
| `FLEXSCAN_WEBHOOK_ASSINATURA` | (v1.37, hmac-webhook) com `FLEXSCAN_WEBHOOK_ASSINATURA` em `exige`, um webhook cuja assinatura HMAC não vale: sem os headers, incompleta, sem o `v1=`, timestamp fora de 5 min, inválida, ou sem secret conhecido (a rotação falhou). **Só em `exige`, só a recusa** (descartado com 401, a consulta cobre), no máximo um por hora, com as recusas contadas desde o aviso anterior; em `observa`, nada no Telegram, só um WARN no journal por dia e classe (George, 30/11). O texto diz a classe e só os **nomes** dos headers `X-Iflex-*` recebidos, nunca os valores | não |
| `FLEXSCAN_WEBHOOK_INCOERENTE` | (SPEC-FLEXSCAN-v1) retrato do webhook que não bate com a ordem (ClOrdID, conta, símbolo, lado, usuário, quantidade): descartado (forjado ou bug) | sim |
| `FLEXSCAN_ESTADO_INESPERADO` | (SPEC-FLEXSCAN-v1) ordem da Flexscan em estado 4/8/9 (UNBALANCED, SUSPENDING, SUSPENDED) ou com o gatilho mudado sem pedido nosso; o preço limite ajustado ao túnel pela Flexscan **não** gera alerta (evento `FLX-PRECO`) | sim |

## Códigos de recusa do `POST /ordens`

"Por limite" = conta para a parada automática de 3 recusas em 1 min.

| Código | Quando | Por limite | Alerta |
|---|---|---|---|
| `UID_NAO_HABILITADO` | ENTRADA do SIMULADOR de uid sem habilitação ativa em `kalmanordemusuario` (só a CLI altera); no REAL, desde a v1.35, os códigos `REAL_*` da aprovação | não | — |
| `CONFIG_USUARIO_INDISPONIVEL` | `acusuario` ou a habilitação ilegíveis (banco) | não | `USUARIO_CONFIG` |
| `CONFIG_USUARIO_INVALIDA` | JSON do ambiente inválido, sem `Robo.CORSeqId`, uid sem linha em `acusuario`, ou 9999 sem a conta QUANT no SIMULADOR | não | `USUARIO_CONFIG` |
| `CONECTOR_NAO_HABILITADO` | (SPEC-FLEXSCAN-v1 §14.3) o `Robo.Conector` do GQ não está entre os `conectores` da habilitação do uid | não | — |
| `CONECTOR_INDEFINIDO` | (SPEC-FLEXSCAN-v1 §14.3) o GQ não traz `Robo.Conector` e a habilitação tem mais de um conector | não | — |
| `CONECTOR_DESLIGADO` | (SPEC v1.19.1) `PNT_DESLIGADO=1` e o uid só habilitado no PnT (logo depois da habilitação, antes da conta), ou habilitado nos dois e o GQ escolhe o PnT | não | — |
| `CONECTOR_NAO_CONFIGURADO` | (SPEC-FLEXSCAN-v1 §14) o conector da habilitação é FLEXSCAN e a instância não tem `FLEXSCAN_URL` | não | — |
| `DESTINO_INVALIDO` | `Robo.CORSeqId` (a corretora) fora das conhecidas (85 BTG, 88 Capital), ou 9999 (simulador do GQ) no REAL; a corretora não decide o conector | não | `USUARIO_CONFIG` |
| `DESTINO_PAPER` | (SPEC-AMBIENTES-v1 §0.1) entrada no SIMULADOR de uid cujo destino é o paper (9999 com a conta QUANT): o Kalman não manda ordem ao serviço | não | — |
| `CONECTOR_AMBIENTE` | (SPEC-AMBIENTES-v1 §0.1) o conector não opera no ambiente: o PnT no SIMULADOR (fora da equivalência `ORDENS_AMBIENTE=HML`) | não | — |
| `AMBIENTE_AUSENTE` | (SPEC-AMBIENTES-v1 §1.3) pedido sem `ambiente` e sem `AMBIENTE_PADRAO` | não | — |
| `AMBIENTE_INVALIDO` | `ambiente` diferente de `SIMULADOR` e `REAL` | não | — |
| `AMBIENTE_NAO_PERMITIDO` | o ambiente fora de `AMBIENTES_PERMITIDOS` | não | `AMBIENTE_NAO_PERMITIDO` (crítico), se REAL |
| `REAL_SEM_APROVACAO` | (v1.35) REAL de uid sem aprovação do admin (sem linha REAL, ou `SEM_APROVACAO`) | não | `REAL_RECUSA_ESTADO` |
| `REAL_BLOQUEADO` | (v1.35) REAL de uid bloqueado pelo admin; o motivo traz o do bloqueio | não | `REAL_RECUSA_ESTADO` |
| `REAL_REVOGADO` | (v1.35) REAL de uid revogado: só uma nova aprovação | não | `REAL_RECUSA_ESTADO` |
| `REAL_CADASTRO_INUTILIZAVEL` | (v1.36 §3.2) REAL de uid aprovado com o cadastro do GQ que o sistema não atende; `causa`: `CADASTRO_ILEGIVEL`, `CONECTOR_NAO_ATENDIDO`, `CORRETORA_NAO_ATENDIDA` ou `CONTA_INVALIDA`. No REAL, substitui `DESTINO_INVALIDO`, `CONECTOR_*`, `CONTA_INVALIDA`, `CONTA_AMBIENTE`, `CONFIG_USUARIO_INVALIDA`, `CORRETORA_SEM_CREDENCIAL` e `CONTA_FORA_DA_CORRETORA` | não | `REAL_CADASTRO_INUTILIZAVEL` (uma vez, pelo verificador) |
| `UID_COM_OPERACAO_ABERTA` | (v1.36 §2) REAL de uid com uma operação não final na instância REAL; não conta para a Parada das 50 recusas | não | `UID_COM_OPERACAO_ABERTA` (uma vez por operação) |
| `AMBIENTE_DIVERGENTE` | entrada repetida (mesmo `operacao_id`) com outro ambiente | não | — |
| `CONTA_INVALIDA` | `Robo.CCONroConta` ausente; pela regra do conector da habilitação: PnT só dígitos (o simulador usa `QUANT`); Flexscan até 20 letras, dígitos e hífen | não | `USUARIO_CONFIG` |
| `CONTA_AMBIENTE` | trava da conta por ambiente (SPEC-AMBIENTES-v1 §4.1 item 8) | não | `CONTA_AMBIENTE` (crítico) |
| `SIMBOLO_INVALIDO` | ticker do marketdata não é contrato de WIN | não | `SIMBOLO_INVALIDO` |
| `CAMPO_INVALIDO` | campo ausente ou inválido; SAIDA com uid diferente do da operação | não | — |
| `SEM_STOP` | ENTRADA sem `stop_pts` | não | — |
| `DUPLICADA` | `operacao_id` (e papel) já recebido | não | `DUPLICADA_DIFERENTE` se o conteúdo difere |
| `PARADA` | serviço em parada | não | — |
| `DIVERGENTE` | estado divergente | não | — |
| `SEM_SESSAO` | sessão FIX não logada; pela Flexscan, conector sem token | não | — |
| `PNT_BOLSA_INDISPONIVEL` | disjuntor de bolsa indisponível aberto, ou a bolsa voltou há menos de `DISJUNTOR_ESTAVEL_S` sem rejeição (v1.10 §9) | não | — |
| `CONCILIANDO` | conciliação do logon em andamento | não | — |
| `SEM_CONFIRMACAO` | há ordem sem confirmação do PnT | não | — |
| `SIMBOLO_DIVERGENTE` | SAIDA: a posição está num contrato que não é mais o vigente e o último preço dele tem mais de 60 s (a entrada nunca diverge: vai no vigente) | não | `SAIDA_BLOQUEADA_PRECO_ANTIGO` |
| `FORA_JANELA` | fora de 09:00–14:00 | sim | — |
| `QTD_MAXIMA` | qtd > limite por ordem | sim | — |
| `POSICAO_MAXIMA` | posição + entradas pendentes + qtd > máximo (global: soma de todos os usuários, `LIMITE_POSICAO_MAX`; ou o do uid na habilitação) | sim | — |
| `INTERVALO_MINIMO` | menos de `LIMITE_INTERVALO_ENTRADAS_S` desde a última entrada de qualquer usuário (global; padrão 0 = desligado) | sim | — |
| `ENTRADAS_POR_MINUTO` | `LIMITE_ENTRADAS_MIN` entradas no último minuto, somando todos os usuários (global) | sim | — |
| `ORDENS_POR_MINUTO` | `LIMITE_MENSAGENS_MIN` mensagens ao PnT no último minuto (global); recusa só entradas, nunca saídas | sim | `LIMITE` |
| `ENTRADAS_POR_DIA` | `LIMITE_ENTRADAS_DIA` entradas no dia (global) | sim | `LIMITE` |
| `ENTRADAS_POR_MINUTO_UID` | o uid já teve `LIMITE_ENTRADAS_MIN_UID` entradas no último minuto (v1.10 L; não vale na virada de mão) | não | — |
| `INTERVALO_MINIMO_UID` | menos de `LIMITE_INTERVALO_UID_S` desde a última entrada do uid no mesmo sentido (v1.10 L) | não | — |
| `PERDA_DIARIA` | perda do dia atingida (e BLOQUEAR); só com `LIMITE_PERDA_DIA_PTS` > 0 (o padrão 0 = desligada) | sim | `PARADA` |
| `SEM_PRECO` | sem resposta de preço, `{}`, 404, 400, ou falta preco (ou bid e ask juntos) | sim | — |
| `LEILAO` | `status84 != 0` | sim | — |
| `PRECO_VELHO` | `idade_seg > 3` | sim | — |
| `MERCADO_TRAVADO` | (v1.17) `status84` 0 com bid = ask ou book de um lado só (limite de oscilação); vem antes de `SEM_PRECO`/`BOOK_INVALIDO` | sim | — |
| `BOOK_INVALIDO` | `bid > ask` (bid = ask é `MERCADO_TRAVADO`) | sim | — |
| `BOOK_DESCOLADO` | \|meio − preco\| > 150 | sim | — |
| `ENVIO_FALHOU` | a biblioteca recusou a mensagem antes do fio | não | `RECUSA_PNT` |
| `SEM_POSICAO` | SAIDA sem posição real | não | `SEM_POSICAO` (não quando a operação já foi zerada pelo stop) |
| `LADO_INCOMPATIVEL` | SAIDA com o lado que aumentaria a posição | não | `LADO_INCOMPATIVEL` |
| `CORRETORA_SEM_CREDENCIAL` | (v1.30) no REAL por corretora (`REAL_FLEXSCAN_CORRETORAS`), a corretora da coluna do GQ (`Robo.CORSeqId`) não tem guarda-chuva Flexscan nesta máquina; também no `/destino` | não | — |
| `CONTA_FORA_DA_CORRETORA` | (v1.30) no REAL por corretora, a conta da coluna do GQ não está em `REAL_FLEXSCAN_<NOME>_CONTAS` do guarda-chuva da corretora; também no `/destino` | não | — |
| `BOLETA_DESTINO_DIVERGENTE` | (v1.31) na boleta (modulo `BOLETA`), a `conta` ou a `corretora` informadas não batem com a coluna do GQ do uid naquele ambiente | não | — |
| `CONECTOR_FORA` | (v1.28 §3) SAIDA com o conector da operação fora do ar (sessão caída, sem token, sem resposta, desligado): recusada na hora, nada fica guardado, nem vai por outro conector | não | — |
| `OPERACAO_SUSPENSA` | (v1.28 §3) SAIDA da operação suspensa (o conector caiu com posição): aguardando o admin confirmar a posição na corretora | não | — |
| `RESULTADO_DESCONHECIDO` | (HTTP 503) motor não respondeu a tempo; consultar `GET /ordens/{id}` | não | — |

## Códigos de recusa do `POST /operacoes/{id}/stop` (ajuste da proteção, SPEC v1.4 K)

Nenhum conta para a parada automática; nenhum gera alerta.

| Código | Quando |
|---|---|
| `CAMPO_INVALIDO` | nem `preco_stop` nem `stop_pts`, ou os dois; `preco_stop` ≤ 0; `uid` diferente do da operação; `modulo` inválido |
| `SEM_POSICAO` | operação inexistente (no módulo), encerrada ou com posição zero |
| `SEM_PROTECAO` | operação em saída, ou sem 1014 viva |
| `PROTECAO_DISPARADA` | a 1014 já disparou no PnT (39=B com 20807>0): quem decide são os fills |
| `PROTECAO_LIMITE_REPLACES` | (v1.13) a 1014 já teve `REPLACES_1014_MAX − REPLACES_1014_RESERVA` replaces (95 de 100): a reserva fica para a saída por replace; o trailing segue pelo TRSP do gestor |
| `SEM_PRECO` | sem bid/ask do símbolo da posição com até `PRECO_IDADE_MAX_S` para validar |
| `CONECTOR_FORA` | (v1.28 §3) o conector da operação está fora do ar |
| `OPERACAO_SUSPENSA` | (v1.28 §3) a operação está suspensa (o conector caiu com posição) |
| `STOP_ALEM_DO_PRECO` | comprado com stop >= bid, ou vendido com stop <= ask (depois do arredondamento ao tick): a 1014 dispararia na hora; quem sai é o gestor |
| `RESULTADO_DESCONHECIDO` | (HTTP 503) motor não respondeu a tempo; o pedido segue; reenviar o mesmo é inofensivo |

Aceito: `situacao` = `ENVIADO` (35=G enviado), `AGUARDANDO` (sai quando o pedido em curso da 1014
responder; só o último), `IGNORADO` (menos de `AJUSTE_DEGRAU_MIN_PTS` do que está no PnT).

Precedência na ENTRADA: habilitação → campos → DUPLICADA → PARADA → DIVERGENTE → PNT_BOLSA_INDISPONIVEL → SEM_SESSAO →
SEM_CONFIRMACAO → CONCILIANDO → conta e destino (acusuario) → SIMBOLO_INVALIDO → limites (globais
e do uid) → preço. A SAIDA não olha habilitação nem a conta atual do GQ: usa o que a entrada gravou.

## `POST /sinais` (lote por sinal, SPEC v1.10 §6)

Cada item tem o resultado do `POST /ordens` do papel (os códigos acima, mais `CAMPO_INVALIDO` para
campo desconhecido no item, e `repetido: true` para o item igual a um já recebido). O lote:

| Código | Quando |
|---|---|
| `LOTE_ACEITO` | aceito (200): a parte foi tratada; o resultado de cada item em `resultados` |
| `CAMPO_INVALIDO` | (400) JSON inválido ou com campo desconhecido; `sinal_id` ausente ou fora de `[A-Za-z0-9._:-]{1,64}`; `parte`/`partes` ausentes, `parte` fora de 1..`partes`, `partes` diferente do da primeira parte; nenhum item; `modulo` inválido |
| `LIMITE_LOTE` | (400) mais de `SINAL_MAX_ITENS_PARTE` (1.000) itens na parte, mais de `SINAL_MAX_PARTES` (10) partes, mais de 10.000 no sinal, corpo acima de 1 MB |
| `SINAL_FECHADO` | (400) parte nova de um sinal já fechado (todas as partes chegaram, ou `SINAL_ESPERA_PARTES_MS` depois da primeira) |
| `DUPLICADA` | (400) mesmo `sinal_id` e `parte` com outro corpo (alerta `DUPLICADA_DIFERENTE`); com o mesmo corpo, a resposta original com `repetido: true` |
| `RESULTADO_DESCONHECIDO` | (HTTP 503) o motor não respondeu a tempo; a parte segue; reenviar o mesmo corpo |

## Códigos de recusa das ações de admin (SPEC v1.7 A)

`POST /operacoes/{id}/encerrar`, `POST /operacoes/{id}/cancelar-entrada` e (v1.28 §3)
`POST /operacoes/{id}/confirmar-posicao`. Nenhum conta para a parada automática; nenhum gera alerta
(a não ser o `DIVERGENTE` da posição divergente).

| Código | Quando |
|---|---|
| `CAMPO_INVALIDO` | `motivo` ou `por` ausente; corpo inválido ou com campo desconhecido; `modulo` inválido |
| `OPERACAO_INEXISTENTE` | a operação não existe hoje no módulo |
| `OPERACAO_ENCERRADA` | a operação já está zerada ou encerrada sem entrada |
| `OPERACAO_EM_SAIDA` | a saída já começou (gestor, stop, parada, admin...) |
| `SEM_POSICAO` | encerrar sem posição e sem entrada pendente |
| `SIMBOLO_DIVERGENTE` | encerrar com a posição num contrato que não é mais o vigente e sem preço recente dele |
| `SEM_ENTRADA_PENDENTE` | cancelar-entrada sem entrada viva |
| `COM_POSICAO` | cancelar-entrada com a entrada já executada em parte (usar encerrar) |
| `CONECTOR_FORA` | (v1.28) encerrar/cancelar-entrada com o conector da operação fora do ar; confirmar-posicao antes de o conector voltar |
| `OPERACAO_SUSPENSA` | (v1.28) encerrar/cancelar-entrada na operação suspensa: confirmar a posição antes |
| `OPERACAO_NAO_SUSPENSA` | (v1.28) confirmar-posicao numa operação que não está suspensa |
| `CONCILIANDO` | (v1.28) confirmar-posicao com a conciliação da volta em curso: tentar de novo em instantes |
| `POSICAO_DIVERGENTE` | (v1.28) confirmar-posicao com uma posição diferente de 0 e da do sistema: a operação segue suspensa; alerta `DIVERGENTE` com os números |
| `QUARENTENA_PENDENTE` | (v1.13, `POST /retomar`) há linha na quarentena do banco sem resolução: `kalman-ordens quarentena listar/resolver` antes |
| `RESULTADO_DESCONHECIDO` | (HTTP 503) motor não respondeu a tempo |

Respostas aceitas (`"aceito": true`, com `codigo` e `motivo`, SPEC v1.7 A4):

| Código | Quando |
|---|---|
| `ENCERRANDO` | encerrar aceito: saída iniciada com origem `ADMIN`; a operação fecha com `ZERADA` |
| `CANCELANDO` | cancelar-entrada aceito: cancelamento enviado ao PnT |
| `JA_CANCELANDO` | cancelar-entrada com o cancelamento já em curso: nada de novo |
| `ENCERRADA_FORA` | (v1.28) confirmar-posicao 0 sem ordem viva na corretora: a operação fecha `ENCERRADA_FORA`, sem ordem |
| `CANCELANDO_STOP` | (v1.28) confirmar-posicao 0 com a stop do serviço viva na corretora: o cancelamento dela foi enviado (a única ordem); a operação fecha `ENCERRADA_FORA` quando ele confirmar |
| `JA_ENCERRANDO` | (v1.28) confirmar-posicao repetido com o cancelamento da stop em curso |
| `RETOMADA` | (v1.28) confirmar-posicao com a posição do sistema: a operação volta ao fluxo normal (a stop ausente é recriada) |
| `PARADA_ATIVA` | `POST /parada` aceito |
| `RETOMADO` | `POST /retomar` aceito |

## Respostas das rotas da tela de admin sem instância ou sem conector (SPEC-ADMIN-CONECTORES-v1 §3.6, v1.34)

`GET /pnt/ordens`, `GET /sessao/ao-vivo` e `GET /flexscan/trafego` (ao vivo) → `{erro, codigo,
ambiente, motivo, ambientes_permitidos[, conector, historico]}`. Nenhum gera alerta. As rotas de
histórico (`/historico/*`, `/sessao/eventos`, `/flexscan/trafego?dia=`) leem o banco e não respondem
estes códigos.

| Código | HTTP | Quando |
|---|---|---|
| `INSTANCIA_DESLIGADA` | 409 | o ambiente é válido, mas não tem instância nesta máquina (fora de `AMBIENTES_PERMITIDOS`); `historico` aponta para o que substitui a rota: `/historico/ordens` (do `/pnt/ordens`) ou `/historico/fio` (do ao vivo) |
| `CONECTOR_AUSENTE` | 409 | a instância existe, mas sem esse conector (`PNT_DESLIGADO`; Flexscan não configurada) |
| `SEM_SESSAO` | 503 | (`/pnt/ordens`) o conector existe e a sessão está fora agora: tentar de novo |
| `AMBIENTE_INVALIDO` | 400 | `ambiente` diferente de `SIMULADOR` e `REAL` |

## Habilitação do usuário pelo admin (SPEC v1.8 H)

`POST /usuarios/{uid}/habilitacao` → `{aceito, codigo, motivo}`. Nenhum gera alerta.

| Código | Quando |
|---|---|
| `BLOQUEADO` | aceito: o uid passou a não habilitado (entradas novas recusadas; posição, 1014 e saídas seguem) |
| `DESBLOQUEADO` | aceito: o uid voltou a habilitado |
| `JA_BLOQUEADO` | aceito: já não estava habilitado (ou não tem linha); nada gravado |
| `JA_DESBLOQUEADO` | aceito: já estava habilitado; nada gravado |
| `SEM_HABILITACAO_PREVIA` | recusa: `habilitado: true` para uid sem linha (a 1ª habilitação é pela CLI) |
| `CAMPO_INVALIDO` | recusa: `habilitado`, `motivo` ou `por` ausente; campo desconhecido; uid inválido |
| `USE_APROVACAO_REAL` | (v1.35) 409: `?ambiente=REAL` — o REAL é a aprovação, pelas rotas `/usuarios/{uid}/real/*`; nada gravado |

## Aprovação do REAL pela tela (v1.35, SPEC-TECNICA-REAL-PELA-TELA-F1 §5)

`POST /usuarios/{uid}/real/{aprovar|bloquear|desbloquear|revogar}` → `{aceito, codigo, motivo,
estado, versao}`. Nenhum gera alerta por si. v1.36: o aprovar não envolve conta nem limites (`visto`,
`qtd_max_ordem` e `posicao_max` são aceitos e ignorados) e a ação `limites` saiu (400).

| Código | HTTP | Quando |
|---|---|---|
| `APROVADO` | 200 | aceito: aprovado (sem conta e sem limites; com o cadastro do GQ inutilizável, o motivo avisa) |
| `BLOQUEADO` | 200 | aceito: entradas novas recusadas; posição, 1014 e saídas seguem |
| `DESBLOQUEADO` | 200 | aceito: de volta a APROVADO |
| `REVOGADO` | 200 | aceito: só uma nova aprovação |
| `CAMPO_INVALIDO` | 400 | uid, JSON, ação (inclusive `limites`, desde a v1.36), `motivo` (3 a 200), `por`, `versao` |
| `TRANSICAO_INVALIDA` | 409 | a ação não se aplica ao estado atual |
| `VERSAO_MUDOU` | 409 | a linha mudou depois da ficha que a tela mostrou |
| `CONFIG_USUARIO_INDISPONIVEL` | 503 | o banco do serviço ou o do GQ não respondeu |

## Rejeições e avisos conhecidos do PnT

Códigos e textos vistos nas respostas do PnT (o `[XXX-n]` no 58 de 35=9, 35=8 39=8 e dos avisos
em 150=I), o que significam e o que o motor faz. Todo 35=9 ou 39=8 vira alerta `RECUSA_PNT` com o
texto 58 (v1.19: o 35=9 com 39=2 só se o fill não chegar em `ESPERA_FILL_POS_RECUSA_S`); os avisos
são só informativos. Esta lista é para ler os logs e os alertas; código novo
visto na HML ou em produção entra aqui.

| Código | Texto (58) | Em resposta a | Significado | O que o motor faz | Visto em |
|---|---|---|---|---|---|
| `[DSA-40]` | `Robot Order not found` | cancel (35=F) | a ordem não existe mais no PnT (ou o cancel foi sem 37) | 1014 em erro: recria sob a P8 (v1.1 F17, roteiro 34); demais: `RECUSA_PNT` | log de HML do PT, 2025 |
| `[IS-72]` | `Replacing quantity must be bigger than current cumulative quantity. Cumulative Quantity: '1' OrderQty (38): '1'.` (35=9 com `39=2 434=2 102=99`) | replace (35=G) | a quantidade do replace não é maior que a já executada: **a ordem já executou no PnT**; o fill pode chegar depois do 35=9 (na HML, 100 ms), no ClOrdID vigente, não no do replace rejeitado `RECUSA_PNT` informativo com o 58; a ordem fica no ClOrdID vigente. **Na saída, o 39 terminal do 35=9 (2, 4 ou 8) suspende o repreço** e o motor espera o fill ou o 39=4 por `ESPERA_FILL_POS_RECUSA_S`; sem eles, mass status, e sem estado coerente `SAIDA_SEM_FILL` (v1.3 I1). O motor não decide pelo 102 (`99` = outro) | HML 14/10, saída da operação 900000002 (roteiro 51; `cenarios/referencia/saida-is72-hml-2026-10-14.log`) |
| — | `This strategy was changed to Error state, because offer RealOrder Id: N is Rejected.` (em `150=4 39=4`, ~10 s depois do 39=0) | entrada (35=D 1031) | a BTG recusou a ordem real que o robô DSA mandou; em 17/11 a causa foi a **margem de day trade zerada** no OMS `BTGDAYTRADE`. O motivo real da BTG não vem no FIX (pergunta ao PnT/BTG, SPEC v1.36.2 §7) | v1.36.2: `motivo_rejeicao` = o 58, `ENTRADA_ENCERRADA motivo=REJEITADA_CORRETORA` com o `texto`, sem alerta (D4); na 1014 e na saída, o fluxo do 39=4 de sempre | REAL 17/11 10:55–11:02, ops 234777–234779 (roteiro 137) |
| — (102=1) | `Order cannot be canceled. It has ended already (VO status: Cancelled)` (35=9 com `39=4 102=1`; no alerta, `[1] Order cannot ...`) | cancel (35=F) | a ordem já terminou no PnT (o cancel cruzou com o fim) | v1.36.2: na entrada, só INFO e a espera do relatório final; sem ele em `ESPERA_FILL_POS_RECUSA_S`, `RECUSA_PNT` e mass status | REAL 17/11 11:02, op 234779 (roteiro 137) |
| `[DSA-56]` | `Pure status replace was not possible because of tag SenderLocationID (142);` (no mesmo 58, depois do `[IS-72]`) | replace (35=G) | consequência do IS-72: sem quantidade a mudar, o PnT tentou tratar o pedido como replace só de estado e recusou por causa do 142. Não é problema do 142 em si: o replace anterior da mesma ordem, com o mesmo 142, foi aceito | o mesmo do IS-72 (vêm juntos) | HML 14/10, idem |
| `[DSA-122]` | `Waiting for sent orders to be cancelled, before sending Status=Finished. Remainning open qty: 1.` (em `150=I 39=B`, com `20807`/`20806` > 0) | — (aviso) | a 1014 disparou: a ordem filha está no mercado (`20807` = OpenQty, `20806` = OpenPx), e o PnT espera ela terminar antes do estado final. **Informativo** | o primeiro com `20807>0` publica `PROTECAO_DISPARADA` e arma o gatilho do stop furado (sem fill em `ESPERA_STOP_S` → `STOP_FURADO`); os seguintes, nada (v1.3 J2) | HML 14/10, 1014 da operação 900000003 (roteiro 05; `cenarios/referencia/disparo-1014-hml-2026-10-14.log`) |
| — | `Delaying final state 'Finished' for 3.00 s, timer started.` / `… for 9.19 ms / 3.00 s.` (em `150=I 39=B`, `20807=0`) | — (aviso) | depois do fill, o PnT segura o estado final por 3 s; o `150=I 39=2` vem em seguida. **Informativo** | nada: quem decide são os fills (v1.3 J3) | HML 14/10, idem |

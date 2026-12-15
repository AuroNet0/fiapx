# Operação

Todos os comandos rodam a partir da raiz do repositório. O arquivo do compose
fica em `deploy/`, por isso os exemplos usam `-f deploy/docker-compose.yml`
(o `make` já faz isso).

## Escalar os workers

```sh
# 4 réplicas do worker (o padrão do compose é 2)
docker compose -f deploy/docker-compose.yml up -d --scale worker=4

# voltar para 2
docker compose -f deploy/docker-compose.yml up -d --scale worker=2
```

- **Descoberta automática:**
  - o Prometheus descobre as réplicas por DNS, em até 5 s, sem mudar configuração;
  - o painel "Réplicas do worker no ar" do Grafana mostra o total;
  - em http://localhost:9090/targets aparece um alvo `worker` por réplica.
- **Concorrência por réplica:**
  - a variável é `WORKER_CONCURRENCY` (padrão 2), lida do ambiente pelo compose, por exemplo `WORKER_CONCURRENCY=4 make up`;
  - a capacidade total é `réplicas × WORKER_CONCURRENCY`.
- **Desligamento:**
  - ao reduzir as réplicas, o worker termina os jobs em andamento (até `WORKER_SHUTDOWN_TIMEOUT`, 30 s) antes de sair;
  - um job interrompido volta para a fila.

## DLQ: ver e reprocessar

Há duas DLQs:
- `video.process.dlq`: jobs que esgotaram as 3 entregas ou eram mensagens inválidas;
- `video.failed.dlq`: e-mails que falharam 5 vezes ou eventos inválidos.

**Ver:**
1. Abra http://localhost:15672 (`fiapx` / `fiapx`), aba **Queues and Streams**.
2. A coluna *Messages* mostra quantas mensagens cada DLQ tem; o painel "Profundidade das filas" do Grafana também mostra.
3. Abra a fila e use **Get messages** para ver o conteúdo. Escolha *Ack mode: Nack message requeue true* para não removê-las.
4. O motivo aparece no log do serviço, por exemplo `make logs S=worker` e a mensagem `falha temporária na última tentativa`.

**Reprocessar** (com os plugins `rabbitmq_shovel` e `rabbitmq_shovel_management`, já habilitados em [deploy/rabbitmq/enabled_plugins](../deploy/rabbitmq/enabled_plugins)):
1. Corrija a causa antes (SMTP fora do ar, banco indisponível etc.).
2. Na página da DLQ, abra **Move messages** e informe a fila de destino:
   - `video.failed.dlq` → `video.failed`;
   - `video.process.dlq` → `video.process`.
3. O RabbitMQ cria um shovel temporário que move as mensagens e se apaga sozinho.

Pela API de management, o mesmo movimento fica assim:

```sh
curl -u fiapx:fiapx -X PUT http://localhost:15672/api/parameters/shovel/%2F/reprocessa-dlq \
  -H 'Content-Type: application/json' \
  -d '{"value":{"src-protocol":"amqp091","src-uri":"amqp://","src-queue":"video.failed.dlq",
       "src-delete-after":"queue-length",
       "dest-protocol":"amqp091","dest-uri":"amqp://","dest-queue":"video.failed"}}'
```

O efeito depende da fila de origem:
- **`video.failed.dlq` → `video.failed`:** o notifier envia o e-mail de novo, porque o evento tem tudo o que precisa.
- **`video.process.dlq` → `video.process`:** só reprocessa vídeos que ficaram PROCESSANDO, por exemplo quando o banco caiu na última tentativa.
  - Um vídeo que já está em ERRO é ignorado (estado final), e o arquivo enviado já foi apagado.
  - Nesse caso o usuário precisa reenviar o vídeo.
- **Mensagens inválidas** (JSON malformado ou sem `video_id`/`user_email`) voltam para a DLQ. Para descartá-las, use **Purge Messages** na página da fila.

## Logs

Os logs são JSON (slog), com `service`, `instance`, `video_id` e `attempt` em
cada linha de job. Senhas, tokens e o conteúdo dos e-mails nunca vão para o log.

```sh
make logs                 # todos os serviços
make logs S=worker        # só os workers (as 2 réplicas)
make logs S="api notifier"

# só os erros (com jq instalado)
docker compose -f deploy/docker-compose.yml logs --no-log-prefix worker | jq -c 'select(.level=="ERROR")'

# a história de um vídeo, nos três serviços
docker compose -f deploy/docker-compose.yml logs --no-log-prefix api worker notifier | grep <video_id>
```

## Dashboard

O Grafana fica em http://localhost:3000. O dashboard **FIAP X** abre como página
inicial, com acesso anônimo de leitura; para editar, entre como `admin` / `admin`.

- **Totais:**
  - uploads aceitos, vídeos concluídos, vídeos com erro e e-mails enviados;
  - jobs na fila `video.process`;
  - réplicas do worker no ar.
- **Paralelismo (RF01):**
  - jobs em andamento por instância do worker;
  - vídeos processados por instância.
- **Filas (RF02):** profundidade de `video.process`, `video.failed` e das DLQs.
- **Desempenho:**
  - uploads e vídeos processados por minuto;
  - duração do processamento (p50/p95);
  - e-mails por minuto;
  - taxa de erros 5xx da api.

Os contadores totais recomeçam do zero quando um container reinicia (veja as
[limitações](arquitetura.md#limitações-conhecidas-e-próximos-passos)).

## Troubleshooting

| Sintoma | Causa provável | Solução |
|---|---|---|
| `make up` falha com `port is already allocated` / `bind: address already in use` | outra aplicação usa uma das portas: 8080, 5432, 5672, 15672, 1025, 8025, 9090 ou 3000 | descubra o processo (`netstat -ano \| findstr :8080` no Windows, `lsof -i :8080` no Linux/macOS) e pare-o, ou mude a porta publicada no compose |
| O RabbitMQ não sobe ou as filas ficam com os argumentos antigos depois de mudar `definitions.json` | o volume `rabbitmqdata` guarda a topologia anterior, e o RabbitMQ não altera os argumentos de uma fila existente | `make reset && make up` (apaga também o banco e os vídeos) |
| Uma mudança no `001_init.sql` não aparece no banco | o script só roda com o volume do Postgres vazio | `make reset && make up` |
| A api responde 503 `serviço temporariamente indisponível` no upload | o RabbitMQ está fora do ar ou ainda subindo | `make ps`; espere o `rabbitmq` ficar `healthy` e reenvie |
| Os vídeos ficam PENDENTE | não há worker no ar | `make ps` e `make logs S=worker`; `docker compose -f deploy/docker-compose.yml up -d worker` |
| Nenhum e-mail no Mailpit | o notifier está parado, ou o evento está na `video.failed.dlq` | `make logs S=notifier`; veja a [DLQ](#dlq-ver-e-reprocessar) |
| Windows: `make` não encontrado | o make não vem com o Windows | instale o make (por exemplo `winget install ezwinports.make`) e rode no Git Bash, ou execute direto os comandos do [Makefile](../Makefile) |
| Windows/Git Bash: `docker run -v "$PWD":...` monta um caminho errado | o Git Bash converte caminhos POSIX | use `MSYS_NO_PATHCONV=1` e `$(pwd -W)` |
| Windows: o script falha com `\r: command not found` | o arquivo foi salvo com CRLF | o [.gitattributes](../.gitattributes) força LF; rode `git add --renormalize .` ou reconfigure o editor |
| `make samples` demora na primeira vez | ele constrói a imagem do worker (que tem o ffmpeg) se ela não existir | é esperado; depois o comando fica rápido |

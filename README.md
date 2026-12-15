# FIAP X - Processador de vídeos

[![CI](https://github.com/AuroNet0/fiapx/actions/workflows/ci.yml/badge.svg)](https://github.com/AuroNet0/fiapx/actions/workflows/ci.yml)

Um usuário autenticado envia vídeos e o sistema extrai 1 frame por segundo com o
ffmpeg, gera um ZIP com as imagens e libera o download. O processamento é
assíncrono, através de uma fila: a api responde na hora, os workers processam
vários vídeos em paralelo e o usuário recebe um e-mail se o processamento falhar.

Projeto do Hackathon Pós-Tech SOAT (FIAP). Ele parte de um monolito
([legacy/](legacy/)) e o reestrutura em serviços.

**Stack:**
- Go 1.27 com Gin;
- PostgreSQL 19 e RabbitMQ 4.4 (filas quorum);
- ffmpeg;
- Mailpit (SMTP de desenvolvimento);
- Prometheus e Grafana;
- Docker Compose;
- GitHub Actions, com as imagens publicadas no GHCR.

## Como rodar

Pré-requisitos:
- Docker (com o Compose v2) e make. Go e ffmpeg não são necessários: tudo roda em containers.
- Os scripts de demonstração e de teste usam `sh` e `curl`. No Windows, rode os comandos no Git Bash.

```sh
make up        # build das imagens e sobe tudo (api, 2 workers, notifier e infraestrutura)
make samples   # gera os vídeos de teste em samples/ (ok-5s, ok-12s, corrompido, nao-e-video)
make demo      # envia 10 vídeos em paralelo e acompanha até o fim (make demo N=30 para mais)
make e2e       # teste ponta a ponta: sai com erro se algo não sair como esperado
make reset     # derruba tudo e APAGA os volumes (banco, filas, vídeos)
```

Outros alvos: `make down`, `make ps`, `make logs S=worker`, `make test`, `make lint` e `make cover`.
A lista completa sai em `make help`.

| Serviço | URL | Credenciais (só desenvolvimento) |
|---|---|---|
| API | http://localhost:8080 | usuário cadastrado via `/auth/register` |
| RabbitMQ (management) | http://localhost:15672 | `fiapx` / `fiapx` |
| Mailpit (e-mails) | http://localhost:8025 | sem login |
| Prometheus | http://localhost:9090 | sem login |
| Grafana (dashboard "FIAP X") | http://localhost:3000 | anônimo só leitura; admin: `admin` / `admin` |
| PostgreSQL | localhost:5432 | `fiapx` / `fiapx`, banco `fiapx` |

## Exemplo rápido com curl

Rode depois do `make up` e do `make samples`. O `jq` é opcional: sem ele, copie o
token e o id das respostas.

```sh
API=http://localhost:8080

# 1. cadastro (201; 409 se o e-mail já existir)
curl -s -X POST $API/auth/register -H 'Content-Type: application/json' \
  -d '{"email":"ana@example.com","password":"senha-forte-123"}'

# 2. login: guarda o token
TOKEN=$(curl -s -X POST $API/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"ana@example.com","password":"senha-forte-123"}' | jq -r .access_token)

# 3. upload (multipart, campo "video"): 202 com o id do vídeo
ID=$(curl -s -X POST $API/videos -H "Authorization: Bearer $TOKEN" \
  -F "video=@samples/ok-5s.mp4" | jq -r .id)

# 4. status: PENDENTE -> PROCESSANDO -> CONCLUIDO (ou ERRO)
curl -s $API/videos/$ID -H "Authorization: Bearer $TOKEN"
curl -s $API/videos -H "Authorization: Bearer $TOKEN"     # todos os vídeos do usuário

# 5. download do ZIP (409 enquanto não estiver CONCLUIDO)
curl -s -o frames.zip $API/videos/$ID/download -H "Authorization: Bearer $TOKEN"
```

Todos os endpoints estão em [docs/api.md](docs/api.md), que também explica como
usar a coleção do Bruno em [api-collection/](api-collection/).

## Variáveis de ambiente

Os valores padrão estão no [.env.example](.env.example). O compose já define os
valores do ambiente local.

| Variável | Serviço | Padrão | Descrição |
|---|---|---|---|
| `LOG_LEVEL` | todos | `info` | `debug`, `info`, `warn` ou `error` (logs em JSON) |
| `HTTP_PORT` | api | `8080` | porta HTTP |
| `MAX_UPLOAD_BYTES` | api | `524288000` | tamanho máximo do vídeo (500 MB) |
| `UPLOAD_TIMEOUT` | api | `15m` | prazo das requisições de upload e download |
| `JWT_SECRET` | api | (obrigatória) | segredo HMAC dos tokens; troque fora do ambiente local |
| `JWT_TTL` | api | `24h` | validade do token |
| `DATABASE_URL` | api, worker | `postgres://fiapx:fiapx@localhost:5432/fiapx?sslmode=disable` | PostgreSQL |
| `RABBITMQ_URL` | todos | `amqp://guest:guest@localhost:5672/` | RabbitMQ (no compose: usuário `fiapx`) |
| `DATA_DIR` | api, worker | `./data` | raiz do volume compartilhado (`uploads/` e `outputs/`) |
| `FFMPEG_PATH` | worker | `ffmpeg` | binário do ffmpeg |
| `FRAMES_PER_SECOND` | worker | `1` | frames extraídos por segundo de vídeo |
| `FFMPEG_TIMEOUT` | worker | `10m` | tempo máximo do ffmpeg por vídeo |
| `WORKER_CONCURRENCY` | worker | `2` | vídeos processados em paralelo por réplica (também é o prefetch) |
| `MAX_DELIVERY_ATTEMPTS` | worker | `3` | entregas de um job; anda junto com o `x-delivery-limit` (2) da fila |
| `WORKER_SHUTDOWN_TIMEOUT` | worker | `30s` | espera pelos jobs em andamento no desligamento |
| `SMTP_HOST` / `SMTP_PORT` | notifier | `localhost` / `1025` | servidor SMTP (Mailpit no compose) |
| `SMTP_USERNAME` / `SMTP_PASSWORD` | notifier | vazios | autenticação SMTP (opcional) |
| `SMTP_FROM` | notifier | `FIAP X <noreply@fiapx.local>` | remetente |
| `SMTP_TIMEOUT` | notifier | `10s` | tempo máximo de um envio |
| `NOTIFIER_CONCURRENCY` | notifier | `1` | e-mails enviados em paralelo |
| `METRICS_PORT` | worker, notifier | `9100` | porta de `/metrics` e `/healthz` (a api usa a própria `HTTP_PORT`) |
| `GRAFANA_ADMIN_PASSWORD` | grafana | `admin` | senha do admin do Grafana |

## Estrutura

```text
cmd/            api, worker e notifier (um main por serviço)
internal/       auth, config, httpapi, video, storage, queue, processor,
                repository, notify, worker, observability
deploy/         docker-compose.yml, migrations SQL, RabbitMQ, Prometheus, Grafana
scripts/        vídeos de teste, demo, e2e e cobertura
api-collection/ coleção do Bruno
docs/           documentação
legacy/         monolito original (só referência)
```

## Documentação

- [Arquitetura](docs/arquitetura.md): diagramas, filas, modelo de dados, requisitos, decisões e limitações.
- [API](docs/api.md): endpoints, erros e coleção do Bruno.
- [Operação](docs/operacao.md): escala, DLQ, logs, dashboard e troubleshooting.
- [Roteiro do vídeo](docs/roteiro-video.md): apresentação de até 10 minutos.
- [Entrega](docs/entrega.md): checklist dos entregáveis.

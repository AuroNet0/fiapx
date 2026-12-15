# FIAP X - Processador de vídeos

## Objetivo
Usuário autenticado envia vídeos; o sistema extrai 1 frame por segundo (ffmpeg), gera um ZIP e permite o download. Processamento assíncrono, escalável e sem perda de requisições.

## Requisitos (resumo)
- **RF01** processar vários vídeos ao mesmo tempo
- **RF02** não perder requisições em picos
- **RF03** protegido por usuário e senha
- **RF04** listar status dos vídeos do usuário
- **RF05** notificar usuário por e-mail em caso de erro
- **RF06** upload de vídeo e download do ZIP
- **RT**: persistência, arquitetura escalável, GitHub, testes, CI/CD

## Arquitetura
Monorepo Go, um único `go.mod` (módulo: `github.com/AuroNet0/fiapx`), três serviços:

- **cmd/api**: cadastro/login (bcrypt + JWT), `POST /videos` (grava arquivo + registro PENDENTE + publica job + responde 202), `GET /videos`, `GET /videos/{id}`, `GET /videos/{id}/download`. Sempre filtrado pelo usuário do token.
- **cmd/worker**: consome a fila `video.process`, roda ffmpeg (`exec.CommandContext` com timeout), gera ZIP, atualiza status (PENDENTE -> PROCESSANDO -> CONCLUIDO | ERRO). Ack manual só no fim; até 3 tentativas; depois DLQ e publica evento `video.failed`. Idempotente (ignora vídeo já CONCLUIDO). Concorrência via `WORKER_CONCURRENCY` e réplicas.
- **cmd/notifier**: consome `video.failed` e envia e-mail via SMTP (Mailpit em dev).

Pacotes em `internal/`:
- `config`
- `auth`
- `video` (domínio + serviço)
- `httpapi` (roteador Gin, middlewares e handlers HTTP da api)
- `storage` (interface `Storage`; implementação em volume local)
- `queue` (RabbitMQ)
- `processor` (interface `FrameExtractor`; implementação ffmpeg)
- `notify`
- `repository` (PostgreSQL)
- `observability`

Infra (`deploy/`):
- `docker-compose.yml` com postgres, rabbitmq (management), mailpit, api, worker (2 réplicas), notifier, prometheus, grafana
- Migrations SQL em `deploy/migrations`
- Definições do RabbitMQ em `deploy/rabbitmq/definitions.json`

## Banco
- `users(id uuid pk, email unique, password_hash, created_at)`
- `videos(id uuid pk, user_id fk, original_name, status, frame_count, zip_path, error_message, attempts, created_at, updated_at)`, índice `(user_id, created_at)`

## Decisões (não mudar sem perguntar)
- RabbitMQ (não Kafka); só PostgreSQL (sem Redis); volume compartilhado atrás da interface `Storage` (sem MinIO/S3); Docker Compose (Kubernetes opcional); CD = publicar imagens no GHCR; JWT na própria api; Mailpit para e-mail.
- Sem front-end: demonstração via coleção do Bruno (`api-collection/`).

## Convenções
- Go estável mais recente; Gin como framework HTTP; log com `slog` em JSON; configuração por variáveis de ambiente (`.env.example`).
- IDs sempre UUID. Nunca ignorar erros. Mensagens de erro genéricas para o cliente, detalhe só no log.
- Depender de interfaces para permitir testes com mocks. Todo código novo vem com testes unitários.
- Se `go` ou `ffmpeg` não estiverem instalados na máquina, compilar e testar via Docker (ex.: `docker run --rm -v "$PWD":/src -w /src golang:<versão> go test ./...`).
- Trabalhar uma etapa por vez; ao final de cada etapa: rodar build e testes, listar o que foi feito e os arquivos alterados, e parar.

## Estado atual
Etapas concluídas:
1. estrutura do monorepo;
2. infraestrutura local (compose, postgres, rabbitmq);
3. cadastro, login e JWT;
4. upload, listagem e download;
5. worker com retry, DLQ e idempotência;
6. notifier;
7. observabilidade;
8. testes e CI/CD;
9. documentação e entrega.

- Documentação: `README.md` e `docs/` (arquitetura, api, operacao, roteiro-video, entrega). Coleção do Bruno em `api-collection/`. Monolito original em `legacy/` (só referência).
- Fluxo de trabalho: cada etapa numa branch com PR; o merge é feito pelo usuário. Commits só com o autor AuroNet0, sem co-autor.

## Comandos
- `make up` / `make down` / `make reset` (apaga os volumes) / `make ps` / `make logs S=worker`
- `make samples` (vídeos de teste), `make demo N=20` (carga + dashboard), `make e2e` (ponta a ponta; exige up + samples)
- `make test`, `make lint`, `make cover` (meta de 80% nos pacotes `internal/`)
- golangci-lint: `docker run --rm -v "$PWD":/app -w /app golangci/golangci-lint:v2.16.0 golangci-lint run`
- Testes de integração: `TEST_DATABASE_URL` e `TEST_RABBITMQ_URL` apontando para o compose (ver o job `integration` em `.github/workflows/ci.yml`)
- Escala: `docker compose -f deploy/docker-compose.yml up -d --scale worker=4`
- No Windows/Git Bash: `MSYS_NO_PATHCONV=1` e `$(pwd -W)` nos `docker run -v`

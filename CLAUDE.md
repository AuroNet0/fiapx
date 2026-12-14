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
Monorepo Go, um único `go.mod` (módulo: `github.com/<usuario>/fiapx` — perguntar o usuário do GitHub se necessário), três serviços:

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
- Sem front-end: demonstração via coleção Bruno/Postman.

## Convenções
- Go estável mais recente; Gin como framework HTTP; log com `slog` em JSON; configuração por variáveis de ambiente (`.env.example`).
- IDs sempre UUID. Nunca ignorar erros. Mensagens de erro genéricas para o cliente, detalhe só no log.
- Depender de interfaces para permitir testes com mocks. Todo código novo vem com testes unitários.
- Se `go` ou `ffmpeg` não estiverem instalados na máquina, compilar e testar via Docker (ex.: `docker run --rm -v "$PWD":/src -w /src golang:<versão> go test ./...`).
- Trabalhar uma etapa por vez; ao final de cada etapa: rodar build e testes, listar o que foi feito e os arquivos alterados, e parar.

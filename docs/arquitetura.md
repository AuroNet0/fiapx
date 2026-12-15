# Arquitetura

## Visão geral

O FIAP X tem três serviços Go, todos no mesmo repositório e com um único `go.mod`:

- **api** ([cmd/api](../cmd/api/main.go)):
  - cuida do cadastro e do login (bcrypt + JWT);
  - recebe o upload do vídeo, grava o arquivo, cria o registro PENDENTE, publica um job e responde **202**;
  - lista os vídeos, mostra o status e entrega o ZIP;
  - toda consulta é filtrada pelo usuário do token.
- **worker** ([cmd/worker](../cmd/worker/main.go)):
  - consome a fila `video.process`, roda o ffmpeg (1 frame por segundo), gera o ZIP e atualiza o status;
  - roda com 2 réplicas, e cada uma processa `WORKER_CONCURRENCY` vídeos em paralelo.
- **notifier** ([cmd/notifier](../cmd/notifier/main.go)): consome o evento `video.failed` e envia o e-mail de erro ao usuário por SMTP.

Os serviços se comunicam assim:
- **RabbitMQ:** filas quorum com ack manual e dead-letter;
- **PostgreSQL:** usuários e vídeos;
- **volume compartilhado:** vídeos enviados e ZIPs, atrás da interface `Storage`.

O Prometheus coleta as métricas dos três serviços e do RabbitMQ, e o Grafana mostra o dashboard.

### Diagrama de containers (C4 nível 2)

```mermaid
flowchart LR
    user(["Usuário<br/>(curl, Bruno)"])

    subgraph fiapx["FIAP X (docker compose)"]
        api["api<br/>Go + Gin<br/>auth, upload, status, download"]
        worker["worker x2<br/>Go + ffmpeg<br/>frames e ZIP"]
        notifier["notifier<br/>Go<br/>e-mail de erro"]
        pg[("PostgreSQL<br/>users, videos")]
        mq[["RabbitMQ<br/>video.process<br/>video.failed + DLQs"]]
        vol[("volume /data<br/>uploads/ e outputs/")]
        prom["Prometheus"]
        graf["Grafana"]
    end

    mail["Mailpit<br/>(SMTP de dev)"]

    user -- "HTTP/JSON + JWT" --> api
    api -- "SQL" --> pg
    api -- "grava vídeo / lê ZIP" --> vol
    api -- "publica job (confirm)" --> mq
    mq -- "consome video.process" --> worker
    worker -- "SQL (status)" --> pg
    worker -- "lê vídeo / grava ZIP" --> vol
    worker -- "publica video.failed" --> mq
    mq -- "consome video.failed" --> notifier
    notifier -- "SMTP" --> mail
    prom -. "scrape /metrics" .-> api
    prom -. "scrape (DNS, 1 alvo por réplica)" .-> worker
    prom -. "scrape" .-> notifier
    prom -. "scrape :15692" .-> mq
    graf -- "PromQL" --> prom
```

## Fluxos

### (a) Upload até o 202

A ordem garante que nenhum upload aceito se perca: o 202 só sai depois que o
broker confirma o job ([internal/video/service.go](../internal/video/service.go)).

```mermaid
sequenceDiagram
    autonumber
    actor U as Usuário
    participant A as api
    participant S as volume (Storage)
    participant DB as PostgreSQL
    participant Q as RabbitMQ

    U->>A: POST /videos (multipart "video", Bearer token)
    A->>A: valida token, extensão e magic bytes (video/*)
    A->>S: grava uploads/<id>.<ext> (stream, sem carregar na memória)
    A->>DB: INSERT videos (status PENDENTE)
    A->>Q: publica {"video_id"} em video.process (persistente)
    Q-->>A: confirmação (publisher confirm)
    A-->>U: 202 {id, status: PENDENTE, links}
    Note over A,Q: se a publicação falhar: apaga o registro e o arquivo e responde 503 (Retry-After: 5)
```

### (b) Processamento com sucesso

```mermaid
sequenceDiagram
    autonumber
    participant Q as RabbitMQ (video.process)
    participant W as worker
    participant DB as PostgreSQL
    participant S as volume (Storage)

    Q->>W: entrega o job (prefetch = WORKER_CONCURRENCY)
    W->>DB: UPDATE status = PROCESSANDO, attempts + 1
    Note over W,DB: já CONCLUIDO ou ERRO: ack sem reprocessar (idempotência)
    W->>S: lê uploads/<id>.<ext>
    W->>W: ffmpeg -vf fps=1 (diretório temporário do job)
    W->>S: grava outputs/<id>.zip
    W->>DB: UPDATE status = CONCLUIDO, frame_count, zip_path
    W->>S: apaga o vídeo enviado
    W->>Q: ack
```

### (c) Falha permanente com e-mail

Um vídeo corrompido faz o ffmpeg falhar ou não gerar nenhum frame. Repetir não
adianta, então o job não tem novas tentativas.

```mermaid
sequenceDiagram
    autonumber
    participant Q as RabbitMQ
    participant W as worker
    participant DB as PostgreSQL
    participant N as notifier
    participant M as Mailpit

    Q->>W: entrega o job (video.process)
    W->>DB: status = PROCESSANDO
    W->>W: ffmpeg falha (erro permanente)
    W->>DB: busca o e-mail do dono
    W->>Q: publica video.failed (antes de marcar ERRO)
    W->>DB: status = ERRO, error_message (mensagem amigável)
    W->>Q: ack
    Q->>N: entrega video.failed
    N->>M: SMTP: "FIAP X: não foi possível processar o vídeo <nome>"
    N->>Q: ack
    Note over N,Q: falha no SMTP: espera 2s x tentativa e devolve à fila (até 5 envios, depois video.failed.dlq)
```

### (d) Falha transitória com retry até a DLQ

Erros de infraestrutura (banco fora do ar, timeout do ffmpeg, falha de disco)
podem passar sozinhos. O job é devolvido à fila com `basic.reject(requeue=true)`.
Nas filas quorum o RabbitMQ conta cada devolução, e com `x-delivery-limit = 2`
o job é entregue no máximo 3 vezes.

```mermaid
sequenceDiagram
    autonumber
    participant Q as RabbitMQ (video.process)
    participant W as worker
    participant DB as PostgreSQL
    participant DLQ as video.process.dlq
    participant N as notifier

    Q->>W: entrega 1
    W->>W: falha transitória
    W->>Q: reject(requeue=true)
    Q->>W: entrega 2 (pode ser outra réplica)
    W->>W: falha transitória
    W->>Q: reject(requeue=true)
    Q->>W: entrega 3 (última: MAX_DELIVERY_ATTEMPTS = 3)
    W->>W: falha transitória
    W->>Q: publica video.failed
    W->>DB: status = ERRO ("Falha temporária no processamento...")
    W->>Q: reject(requeue=false)
    Q->>DLQ: dead-letter via video.dlx
    Q->>N: video.failed -> e-mail ao usuário
```

Se registrar o ERRO ou publicar o evento também falhar na última entrega, o
worker devolve o job à fila. Como o limite já foi atingido, o broker manda o
job para a DLQ e o vídeo fica PROCESSANDO (veja [Limitações](#limitações-conhecidas-e-próximos-passos)).

## Filas e mensagens

A topologia é carregada na inicialização do RabbitMQ a partir de
[deploy/rabbitmq/definitions.json](../deploy/rabbitmq/definitions.json), com
comentários em [rabbitmq.conf](../deploy/rabbitmq/rabbitmq.conf).

| Exchange (routing key) | Fila | Tipo | Limite de entregas | DLQ | Produtor | Consumidor | Mensagem (JSON) |
|---|---|---|---|---|---|---|---|
| `video` (`video.process`) | `video.process` | quorum | `x-delivery-limit: 2` (3 entregas) | `video.process.dlq` | api | worker | `{"video_id": "<uuid>"}` |
| `video` (`video.failed`) | `video.failed` | quorum | `x-delivery-limit: 4` (5 entregas) | `video.failed.dlq` | worker | notifier | `{"video_id", "user_email", "original_name", "error", "failed_at"}` |
| `video.dlx` (`video.process`) | `video.process.dlq` | clássica | - | - | broker (dead-letter) | operação manual | a mensagem original |
| `video.dlx` (`video.failed`) | `video.failed.dlq` | clássica | - | - | broker (dead-letter) | operação manual | a mensagem original |

Todas as mensagens são persistentes (`delivery_mode 2`), `content_type application/json`,
e a publicação usa *publisher confirms* com `mandatory`
([internal/queue/publisher.go](../internal/queue/publisher.go)). O formato está
em [internal/queue/messages.go](../internal/queue/messages.go).

## Modelo de dados

Script de criação: [deploy/migrations/001_init.sql](../deploy/migrations/001_init.sql).
O Postgres executa esse script na primeira inicialização, quando o volume está vazio.

```mermaid
erDiagram
    users ||--o{ videos : "envia"
    users {
        uuid id PK
        text email UK
        text password_hash "bcrypt"
        timestamptz created_at
    }
    videos {
        uuid id PK
        uuid user_id FK
        text original_name
        text status "PENDENTE | PROCESSANDO | CONCLUIDO | ERRO"
        integer frame_count
        text zip_path
        text error_message "mensagem amigável"
        integer attempts
        timestamptz created_at
        timestamptz updated_at
    }
```

A listagem usa o índice `idx_videos_user_created_at (user_id, created_at DESC)`.

### Estados do vídeo

```mermaid
stateDiagram-v2
    [*] --> PENDENTE: upload aceito (202)
    PENDENTE --> PROCESSANDO: worker recebe o job
    PROCESSANDO --> PROCESSANDO: nova tentativa (falha transitória)
    PROCESSANDO --> CONCLUIDO: ZIP gerado
    PROCESSANDO --> ERRO: vídeo inválido ou tentativas esgotadas
    CONCLUIDO --> [*]
    ERRO --> [*]
```

CONCLUIDO e ERRO são estados finais. Um job repetido para um vídeo nesses
estados é confirmado (ack) sem reprocessar e sem mandar um segundo e-mail
([internal/repository/videos.go](../internal/repository/videos.go), `MarkProcessing`).

## Requisitos e rastreabilidade

| Requisito | Solução | Onde está | Como demonstrar |
|---|---|---|---|
| **RF01** processar vários vídeos ao mesmo tempo | 2 réplicas do worker × `WORKER_CONCURRENCY` (2), com prefetch igual à concorrência e um diretório temporário por job | [deploy/docker-compose.yml](../deploy/docker-compose.yml) (`replicas: 2`), [internal/queue/consumer.go](../internal/queue/consumer.go), [internal/processor/processor.go](../internal/processor/processor.go) | `make demo`; painéis "Jobs em andamento por instância" e "Vídeos processados por instância" no Grafana |
| **RF02** não perder requisições em picos | o 202 só sai após a confirmação do broker; filas quorum persistentes; ack manual no fim do job; retry e DLQ | [internal/video/service.go](../internal/video/service.go), [internal/worker/handler.go](../internal/worker/handler.go), [definitions.json](../deploy/rabbitmq/definitions.json) | parar os workers, enviar vídeos, ver a fila crescer ("Profundidade das filas") e esvaziar ao subir os workers |
| **RF03** protegido por usuário e senha | cadastro e login com bcrypt; JWT HS256 em todas as rotas de vídeo; recursos sempre filtrados pelo dono (vídeo de outro usuário dá 404) | [internal/auth](../internal/auth/service.go), [internal/httpapi/router.go](../internal/httpapi/router.go), [internal/repository/videos.go](../internal/repository/videos.go) | `make e2e` (bloco "isolamento entre usuários"); request sem token dá 401 |
| **RF04** listar status dos vídeos | `GET /videos` paginado e `GET /videos/{id}` | [internal/httpapi/videos.go](../internal/httpapi/videos.go) | coleção do Bruno (`list`, `get`) ou o curl do README |
| **RF05** e-mail em caso de erro | o worker publica `video.failed` e o notifier envia por SMTP, com retry e backoff | [internal/worker/handler.go](../internal/worker/handler.go), [internal/notify](../internal/notify/handler.go) | enviar `samples/corrompido.mp4` e abrir o Mailpit (http://localhost:8025) |
| **RF06** upload e download do ZIP | upload em stream (multipart) com limite de tamanho; download com `Content-Disposition` | [internal/httpapi/videos.go](../internal/httpapi/videos.go), [internal/storage/local.go](../internal/storage/local.go) | `make e2e` (confere 5 e 12 frames com `unzip -l`) |
| **RT01** persistência | PostgreSQL (usuários e vídeos) e volume para os arquivos, ambos em volumes Docker | [deploy/migrations/001_init.sql](../deploy/migrations/001_init.sql), [internal/repository](../internal/repository/postgres.go) | `make down && make up`: os dados continuam lá |
| **RT02** arquitetura escalável | serviços sem estado, fila entre a api e os workers, escala horizontal do worker, Prometheus com descoberta das réplicas | seção [Escalabilidade](#escalabilidade) | `docker compose -f deploy/docker-compose.yml up -d --scale worker=4` |
| **RT03** GitHub | repositório versionado, PRs, dependabot | https://github.com/AuroNet0/fiapx | histórico de PRs e commits |
| **RT04** testes | unitários (cobertura mínima de 80% no CI), integração (Postgres e RabbitMQ reais), e2e no compose | `*_test.go`, [scripts/coverage.sh](../scripts/coverage.sh), [scripts/e2e.sh](../scripts/e2e.sh) | `make cover`, `make e2e`, job `test` no Actions |
| **RT05** CI/CD | GitHub Actions: lint, test, integration, security, e2e e build; CD publica as imagens no GHCR com Trivy | [.github/workflows/ci.yml](../.github/workflows/ci.yml) | aba Actions e pacotes no GHCR |

## Escalabilidade

- **Réplicas e concorrência do worker:**
  - o throughput é `réplicas × WORKER_CONCURRENCY` vídeos em paralelo;
  - o prefetch (`basic.qos`) é igual à concorrência, então o RabbitMQ distribui os jobs só para quem tem capacidade livre;
  - para escalar, use `docker compose -f deploy/docker-compose.yml up -d --scale worker=N`.
- **Serviços sem estado:**
  - api, worker e notifier não guardam estado em memória entre requisições: o estado fica no PostgreSQL, no RabbitMQ e no volume;
  - qualquer instância atende qualquer requisição ou job;
  - a api também pode ganhar réplicas atrás de um balanceador (no compose ela publica a porta 8080, então hoje roda com 1 instância).
- **Interface `Storage`:**
  - api e worker dependem de [`video.FileStorage`](../internal/video/video.go) e [`worker.Files`](../internal/worker/handler.go), e não do disco;
  - a implementação atual é o volume local ([internal/storage/local.go](../internal/storage/local.go));
  - trocar por S3 ou MinIO é criar uma nova implementação com `Save`/`Open`/`Remove`/`Resolve`, sem mexer nos casos de uso.
- **Desligamento gracioso:**
  - o worker para de consumir no SIGTERM e espera os jobs em andamento (`WORKER_SHUTDOWN_TIMEOUT`, menor que o `stop_grace_period`);
  - um job interrompido não é confirmado: volta para a fila e outra instância o processa, sem marcar ERRO.
- **Observabilidade que acompanha a escala:**
  - o Prometheus descobre as réplicas do worker por DNS (`dns_sd_configs`) e cria um alvo por réplica sem configuração extra ([deploy/prometheus/prometheus.yml](../deploy/prometheus/prometheus.yml));
  - o painel "Réplicas do worker no ar" mostra o número atual.

## Decisões e alternativas

### ADR 1: RabbitMQ em vez de Kafka
- **Contexto:** os jobs são de trabalho (cada vídeo processado uma vez, por qualquer worker), precisam de ack individual, retry e dead-letter.
- **Decisão:** RabbitMQ 4.4.
- **Alternativas:** Kafka, que é ótimo para streams com replay e alto volume, mas tem retry e DLQ por mensagem feitos à mão e operação mais pesada; SQS, que é pago.
- **Consequências:** retry e DLQ são nativos, e há uma interface web para inspecionar e mover mensagens. O sistema não tem replay de histórico, o que não é necessário aqui.

### ADR 2: filas quorum com `x-delivery-limit`
- **Contexto:** as tentativas precisam ser contadas mesmo se o worker cair no meio do job.
- **Decisão:** filas quorum com `x-delivery-limit` e `x-dead-letter-exchange`. O worker devolve o job com `basic.reject(requeue=true)`; no RabbitMQ 4.x o `nack` não incrementa o contador, por isso o uso de `reject`.
- **Alternativas:** um contador de tentativas no cabeçalho, republicando a mensagem (perde a contagem se o processo morrer); filas de atraso com TTL.
- **Consequências:**
  - o broker conta as entregas e manda para a DLQ sozinho;
  - o `MAX_DELIVERY_ATTEMPTS` do worker precisa andar junto com o limite da fila (um teste verifica isso);
  - não há atraso entre as tentativas do worker.

### ADR 3: só PostgreSQL (sem Redis)
- **Contexto:** há status de vídeo e usuários, mas nenhuma necessidade de cache ou de sessão.
- **Decisão:** só PostgreSQL. O JWT dispensa sessão no servidor e o status é lido direto do banco.
- **Alternativas:** Redis para status ou rate limit.
- **Consequências:** um componente a menos para operar. Leituras muito frequentes de status vão direto ao banco, o que o índice por usuário atende bem.

### ADR 4: volume compartilhado atrás de `Storage` em vez de S3/MinIO
- **Contexto:** vídeos de até 500 MB precisam passar da api para o worker sem custo.
- **Decisão:** um volume Docker compartilhado, acessado só pela interface `Storage`, com proteção contra path traversal.
- **Alternativas:** MinIO (mais um serviço para operar) ou S3 (pago).
- **Consequências:** é simples e rápido, mas api e worker precisam estar no mesmo host. A migração para objeto é localizada (uma nova implementação).

### ADR 5: Docker Compose em vez de Kubernetes
- **Contexto:** o ambiente precisa rodar inteiro na máquina de quem avalia, com custo zero.
- **Decisão:** Docker Compose, com healthchecks, `depends_on` por saúde e réplicas do worker.
- **Alternativas:** Kubernetes (kind ou minikube) com HPA.
- **Consequências:** sobe com um comando, mas o sistema não tem autoescala nem multi-host. As imagens publicadas servem para um futuro deploy em Kubernetes.

### ADR 6: JWT emitido pela própria api em vez de Keycloak/Cognito
- **Contexto:** a autenticação é simples, com e-mail e senha.
- **Decisão:** bcrypt e JWT HS256 (`JWT_TTL` de 24 h), emitidos e validados pela api.
- **Alternativas:** Keycloak (mais um serviço, pesado) ou Cognito (pago, fora do ambiente local).
- **Consequências:** nenhuma dependência externa. Não há refresh token nem revogação (veja Limitações).

### ADR 7: notifier separado e sem banco
- **Contexto:** o e-mail não pode atrasar nem derrubar o processamento.
- **Decisão:** um serviço próprio, que consome `video.failed`. O evento carrega tudo o que o e-mail precisa (e-mail do dono, nome do arquivo, mensagem), então o notifier não acessa o banco.
- **Alternativas:** o worker enviar o e-mail direto.
- **Consequências:**
  - uma falha no SMTP não afeta os vídeos;
  - o e-mail tem retry e DLQ próprios;
  - o notifier escala e falha de forma independente, com menos credenciais.

### ADR 8: publicar o evento antes de marcar ERRO
- **Contexto:** ERRO é um estado final, e um job repetido para um vídeo em ERRO é ignorado.
- **Decisão:** o worker publica `video.failed` e só depois marca ERRO ([`fail`](../internal/worker/handler.go)).
- **Alternativas:** marcar ERRO e depois publicar. Se a publicação falhasse, a nova entrega veria ERRO, ignoraria o job e o e-mail se perderia.
- **Consequências:** o e-mail não se perde. No caso raro de o evento sair e a marcação de ERRO falhar, o usuário pode receber o e-mail duas vezes: é preferível duplicar a perder.

### ADR 9: Mailpit para e-mail
- **Contexto:** o e-mail precisa ser demonstrado sem enviar mensagens reais e sem custo.
- **Decisão:** Mailpit como SMTP de desenvolvimento, com interface web e API.
- **Alternativas:** SendGrid ou SES (pagos, com e-mails reais).
- **Consequências:** o e2e consulta a API do Mailpit para conferir o e-mail. Em produção bastaria apontar o `SMTP_*` para um provedor real.

### ADR 10: CD é publicar imagens no GHCR (custo zero)
- **Contexto:** não há orçamento para nuvem.
- **Decisão:** depois de todo o CI passar, a main e as tags `v*` publicam as 3 imagens no GHCR (sha curto, `latest` e versão), com relatório do Trivy.
- **Alternativas:** deploy em ECS, EKS ou Cloud Run (pagos).
- **Consequências:** o artefato de entrega são as imagens versionadas. O deploy em nuvem foi omitido de propósito.

## Limitações conhecidas e próximos passos

| Limitação | Impacto | Próximo passo |
|---|---|---|
| O volume local exige um único host | api e worker não podem rodar em máquinas diferentes | implementar `Storage` com S3 ou MinIO |
| Sem outbox transacional | se a publicação na fila falha, o upload é desfeito e o cliente recebe 503 (precisa reenviar) | tabela outbox no Postgres e um publicador assíncrono |
| E-mail repetido em caso raro | o evento é publicado e a marcação de ERRO falha, então a nova entrega publica outra vez | chave de deduplicação no notifier (`video_id`) |
| O vídeo pode ficar PROCESSANDO | se o banco cai na última tentativa, o job vai para a `video.process.dlq` e o status não muda | reprocessar a DLQ ([operacao.md](operacao.md#dlq-ver-e-reprocessar)) ou um job de reconciliação |
| JWT sem refresh e sem revogação | um token vazado vale até expirar (24 h) | refresh token curto e lista de revogação |
| `/metrics` da api sem autenticação | expõe contadores na mesma porta pública da api | servir as métricas em porta interna, como no worker e no notifier |
| Os contadores do Grafana zeram ao reiniciar um container | os painéis de total ("Uploads aceitos", "Vídeos concluídos"...) somam os contadores brutos, que recomeçam do zero quando o processo reinicia | trocar por `sum(increase(...[$__range]))`, que tolera reinícios |
| Sem atraso entre as tentativas do worker | uma falha transitória curta pode esgotar as 3 entregas rapidamente | fila de atraso (TTL + DLX) entre as tentativas |
| A api roda com uma única instância no compose | ela não escala horizontalmente no ambiente local | balanceador (por exemplo Traefik) na frente de réplicas da api |

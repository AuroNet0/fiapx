# Entrega

Checklist dos entregáveis do Hackathon e onde cada um está no repositório.

Repositório: https://github.com/AuroNet0/fiapx

| Entregável | Onde | Status |
|---|---|---|
| **Documentação da arquitetura** | [docs/arquitetura.md](arquitetura.md) | ✅ |
| - Desenho da arquitetura (containers C4 nível 2) | [arquitetura.md, visão geral](arquitetura.md#diagrama-de-containers-c4-nível-2) | ✅ |
| - Fluxos (upload, sucesso, falha permanente, retry até a DLQ) | [arquitetura.md, fluxos](arquitetura.md#fluxos) | ✅ |
| - Requisitos funcionais e técnicos atendidos | [arquitetura.md, rastreabilidade](arquitetura.md#requisitos-e-rastreabilidade) | ✅ |
| - Decisões, alternativas e limitações | [arquitetura.md, ADRs](arquitetura.md#decisões-e-alternativas) | ✅ |
| - Referência da API | [docs/api.md](api.md) e a coleção do Bruno em [api-collection/](../api-collection/) | ✅ |
| - Operação (escala, DLQ, logs, troubleshooting) | [docs/operacao.md](operacao.md) | ✅ |
| **Script de criação do banco** | [deploy/migrations/001_init.sql](../deploy/migrations/001_init.sql) (executado pelo Postgres na primeira inicialização) | ✅ |
| **Scripts de criação dos recursos** | | ✅ |
| - Ambiente completo | [deploy/docker-compose.yml](../deploy/docker-compose.yml) (`make up`) | ✅ |
| - Filas, exchanges e DLQs do RabbitMQ | [deploy/rabbitmq/definitions.json](../deploy/rabbitmq/definitions.json) e [rabbitmq.conf](../deploy/rabbitmq/rabbitmq.conf) | ✅ |
| - Monitoramento | [deploy/prometheus/prometheus.yml](../deploy/prometheus/prometheus.yml) e [deploy/grafana/](../deploy/grafana/) | ✅ |
| - Imagens | [Dockerfile](../Dockerfile) (targets `api`, `worker` e `notifier`) | ✅ |
| - Pipeline de CI/CD | [.github/workflows/ci.yml](../.github/workflows/ci.yml) | ✅ |
| **Link do GitHub** | https://github.com/AuroNet0/fiapx, com o [README](../README.md) como ponto de entrada | ✅ |
| - Imagens publicadas (CD) | `ghcr.io/auronet0/fiapx-api`, `fiapx-worker` e `fiapx-notifier` | ✅ |
| **Vídeo de apresentação (até 10 min)** | roteiro em [docs/roteiro-video.md](roteiro-video.md) | ⏳ gravar e adicionar o link aqui: _(link do vídeo)_ |

## Como quem avalia reproduz

```sh
git clone https://github.com/AuroNet0/fiapx.git && cd fiapx
make up        # sobe tudo
make samples   # vídeos de teste
make e2e       # verificação automática ponta a ponta
make demo      # carga de demonstração (acompanhe em http://localhost:3000)
```

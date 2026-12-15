# Roteiro do vídeo (até 10 minutos)

## Checklist de preparação

- [ ] Ambiente com o build feito: `make up` e `make samples` rodados antes (o build e o download das imagens não entram no vídeo).
- [ ] Ambiente limpo antes de gravar: `make reset && make up`, esperando todos os serviços ficarem `healthy` (`make ps`).
- [ ] Contadores zerados: depois do reset, os painéis do Grafana começam do zero.
- [ ] Abas abertas no navegador, nesta ordem:
  1. README no GitHub (https://github.com/AuroNet0/fiapx);
  2. [docs/arquitetura.md](arquitetura.md) no GitHub (diagramas renderizados);
  3. Grafana, http://localhost:3000, com o dashboard FIAP X e intervalo "Last 15 minutes";
  4. RabbitMQ, http://localhost:15672, aba Queues (já logado com `fiapx` / `fiapx`);
  5. Mailpit, http://localhost:8025;
  6. Prometheus, http://localhost:9090/targets;
  7. GitHub Actions (última execução verde da main);
  8. Pacotes do GHCR no perfil do GitHub.
- [ ] Dois terminais na raiz do repositório (Git Bash no Windows), com fonte grande (18 pt ou mais) e tema escuro.
- [ ] Notificações do sistema desligadas e nenhuma janela com dados pessoais aberta.
- [ ] Um ensaio completo com cronômetro.

## Roteiro

### 0:00-1:00 Problema e objetivo

| Tela | Fala |
|---|---|
| README no GitHub | "A FIAP X tinha um monolito que recebia o vídeo, extraía os frames e devolvia um ZIP, tudo dentro da mesma requisição, sem login, sem fila e sem banco. Num pico, tudo dependia de um único processo, e o usuário não era avisado quando algo dava errado." |
| README, seção de stack | "O objetivo foi transformar isso num sistema com usuário e senha, processamento assíncrono e paralelo, que não perde requisições, avisa o usuário por e-mail em caso de erro e tem testes e CI/CD." |

### 1:00-2:30 Documentação e requisitos

| Tela | Fala |
|---|---|
| README: como rodar e tabela de URLs | "Tudo roda com Docker e make: `make up` sobe o ambiente completo." |
| arquitetura.md, tabela de rastreabilidade | "Cada requisito, RF01 a RF06 e RT01 a RT05, tem a solução, o lugar no código e como demonstrar. Vou mostrar vários deles funcionando daqui a pouco." |
| docs/ (lista: api, operacao, entrega) | "Há também a referência da API com a coleção do Bruno, o guia de operação (escala, DLQ e troubleshooting) e as limitações conhecidas, documentadas com honestidade." |

### 2:30-5:00 Arquitetura

| Tela | Fala |
|---|---|
| Diagrama de containers | "São três serviços Go: a api, os workers (2 réplicas) e o notifier. A api grava o vídeo num volume, cria o registro no PostgreSQL e publica um job no RabbitMQ. Os workers rodam o ffmpeg e geram o ZIP. Quando um vídeo falha, o notifier manda o e-mail." |
| Sequência (a), upload | "O 202 só sai depois que o RabbitMQ confirma o job. Se a fila falhar, o upload é desfeito e o cliente recebe 503: nenhuma requisição aceita fica sem processamento." |
| Sequência (d), retry até a DLQ | "As filas são quorum, com limite de entregas. Uma falha temporária volta para a fila e tenta até 3 vezes. Depois disso o job vai para a DLQ e o usuário é avisado. Um vídeo corrompido não tem novas tentativas, porque repetir não adianta." |
| Seção de decisões (ADRs) | "As principais decisões foram: RabbitMQ em vez de Kafka, porque são jobs de trabalho com retry e DLQ nativos; só PostgreSQL, sem Redis; volume atrás de uma interface Storage, que permite trocar por S3; Compose em vez de Kubernetes; e CD publicando as imagens no GHCR, com custo zero." |

### 5:00-9:30 Projeto funcionando

| Tempo | Tela | Ação | Fala |
|---|---|---|---|
| 5:00 | Terminal 1 | `make ps` | "O ambiente está no ar: api, 2 workers, notifier e a infraestrutura, todos healthy." |
| 5:15 | Grafana | mostrar os painéis zerados | "Este é o dashboard que vamos acompanhar." |
| 5:30 | Terminal 1 | `make demo N=20` | "O script cadastra um usuário e envia 20 vídeos em paralelo, um deles corrompido." |
| 5:45 | Grafana | "Jobs em andamento por instância" e "Vídeos processados por instância" | "As duas réplicas processam ao mesmo tempo, 2 vídeos cada: esse é o RF01." |
| 6:30 | Terminal 1 | resumo final da demo | "Todos terminaram: 19 concluídos com o número de frames e 1 com erro, que mostra a mensagem amigável." |
| 6:45 | Mailpit | abrir o e-mail | "O usuário recebeu o e-mail avisando que o vídeo corrompido não pôde ser processado (RF05)." |
| 7:15 | Terminal 1 | `docker compose -f deploy/docker-compose.yml stop worker` | "Agora vou simular os workers fora do ar num pico." |
| 7:25 | Terminal 2 | `make demo N=20` | "Os uploads continuam sendo aceitos com 202." |
| 7:40 | RabbitMQ (Queues) e Grafana ("Profundidade das filas") | mostrar `video.process` com 20 mensagens | "Os jobs ficam guardados na fila, sem perda." |
| 8:00 | Terminal 1 | `docker compose -f deploy/docker-compose.yml start worker` | "Os workers voltaram, e a fila esvazia sozinha: esse é o RF02." |
| 8:30 | Terminal 1 | `docker compose -f deploy/docker-compose.yml up -d --scale worker=4` | "Para escalar, basta aumentar as réplicas." |
| 8:45 | Prometheus /targets e Grafana ("Réplicas do worker no ar") | mostrar 4 alvos | "O Prometheus descobre as réplicas novas sozinho, sem configuração." |
| 9:00 | GitHub Actions | última execução da main | "A cada push o CI roda lint, testes unitários com cobertura mínima de 80%, integração, govulncheck, teste ponta a ponta e build. Na main, o CD publica as imagens." |
| 9:15 | GHCR | pacotes fiapx-api, fiapx-worker e fiapx-notifier | "As imagens versionadas no GHCR são o artefato de entrega, com o relatório do Trivy." |

### 9:30-10:00 Encerramento

| Tela | Fala |
|---|---|
| README | "Resumindo: o processamento é assíncrono e paralelo, nenhuma requisição se perde, o usuário é avisado por e-mail, há testes em três níveis, CI/CD e observabilidade, tudo com custo zero. As limitações e os próximos passos estão no documento de arquitetura. Obrigado!" |

## Dicas

- Se o `make demo` terminar rápido demais para o Grafana mostrar o paralelismo, use `N=40`.
- Depois da gravação, volte para 2 réplicas: `docker compose -f deploy/docker-compose.yml up -d --scale worker=2`.

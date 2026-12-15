# FIAP X - atalhos de desenvolvimento.
# Se o Go não estiver instalado, test e lint rodam dentro de um container golang.

COMPOSE    := docker compose -f deploy/docker-compose.yml
GO_VERSION := 1.27.5
N          ?= 10
COVER_MIN  ?= 80
PKGS       := ./...
FMT_DIRS   := cmd internal

ifeq ($(shell command -v go 2>/dev/null),)
  GO_RUN := docker run --rm -v "$(CURDIR)":/src -v fiapx-gomod:/go/pkg/mod -w /src golang:$(GO_VERSION)
else
  GO_RUN :=
endif

.PHONY: help up down logs ps test lint cover reset samples demo e2e

help: ## Lista os alvos disponíveis
	@grep -E '^[a-z]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-8s %s\n", $$1, $$2}'

up: ## Sobe todo o ambiente (build das imagens incluído)
	$(COMPOSE) up -d --build

down: ## Derruba o ambiente, mantendo os volumes
	$(COMPOSE) down

logs: ## Acompanha os logs (ex.: make logs S=worker)
	$(COMPOSE) logs -f --tail=100 $(S)

ps: ## Estado dos containers
	$(COMPOSE) ps

test: ## Testes unitários
	$(GO_RUN) go test -count=1 -cover $(PKGS)

lint: ## go vet + verificação de formatação (gofmt)
	$(GO_RUN) sh -c 'go vet $(PKGS) && out=$$(gofmt -l $(FMT_DIRS)) && if [ -n "$$out" ]; then echo "Arquivos sem gofmt:"; echo "$$out"; exit 1; fi'

cover: ## Cobertura dos pacotes internal/ (coverage.out e coverage.html); falha abaixo de COVER_MIN
	$(GO_RUN) env COVER_MIN=$(COVER_MIN) sh scripts/coverage.sh

reset: ## Derruba o ambiente e APAGA os volumes (banco, filas, vídeos)
	$(COMPOSE) down -v

samples: ## Gera vídeos de teste em samples/ (usa a imagem do worker)
	sh scripts/sample-videos.sh

demo: ## Carga de demonstração: envia N vídeos (padrão 10) e acompanha até o fim (ex.: make demo N=30)
	N=$(N) sh scripts/demo-load.sh

e2e: ## Teste ponta a ponta contra o ambiente do compose (make up + make samples antes)
	sh scripts/e2e.sh

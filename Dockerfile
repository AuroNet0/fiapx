# syntax=docker/dockerfile:1
#
# Imagens dos serviços FIAP X. Um target por serviço:
#   docker build --target api      -t fiapx-api .
#   docker build --target worker   -t fiapx-worker .
#   docker build --target notifier -t fiapx-notifier .
#
# Todas as imagens rodam com o UID 65532 (usuário "nonroot" do distroless),
# para que api e worker leiam e gravem no mesmo volume /data.

ARG GO_VERSION=1.27.5
ARG ALPINE_VERSION=3.25

# -----------------------------------------------------------------------------
# build: compila os três binários
# -----------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
WORKDIR /src

# Dependências primeiro: esta camada só é refeita quando go.mod/go.sum mudam.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# Diretório de dados com o dono certo, copiado para as imagens finais
# (o distroless não tem shell para criar o diretório).
RUN mkdir -p /out/data

# -----------------------------------------------------------------------------
# api
# -----------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build /out/api /usr/local/bin/api
ENV DATA_DIR=/data
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]

# -----------------------------------------------------------------------------
# notifier
# -----------------------------------------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot AS notifier
COPY --from=build /out/notifier /usr/local/bin/notifier
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/notifier"]

# -----------------------------------------------------------------------------
# worker: precisa do ffmpeg, por isso usa alpine
# -----------------------------------------------------------------------------
FROM alpine:${ALPINE_VERSION} AS worker
RUN apk add --no-cache ffmpeg \
    && addgroup -S -g 65532 nonroot \
    && adduser -S -D -H -u 65532 -G nonroot -s /sbin/nologin nonroot \
    && mkdir -p /data \
    && chown 65532:65532 /data
COPY --from=build /out/worker /usr/local/bin/worker
ENV DATA_DIR=/data
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/worker"]

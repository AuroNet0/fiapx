package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/AuroNet0/fiapx/internal/observability"
)

// Timeouts do servidor HTTP. ReadTimeout e WriteTimeout serão revistos quando
// o upload de vídeos (corpos grandes) entrar.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 15 * time.Second
)

// NewServer cria o http.Server com timeouts.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    1 << 20,
	}
}

// Serve atende em ln até ctx ser cancelado (ex.: SIGTERM) e então faz o
// graceful shutdown, esperando as requisições em andamento terminarem.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener, log *slog.Logger) error {
	return observability.Serve(ctx, srv, ln, log, shutdownTimeout)
}

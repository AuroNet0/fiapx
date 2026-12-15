package observability

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// MetricsHandler expõe as métricas do registry no formato do Prometheus.
func MetricsHandler(reg *prometheus.Registry) http.Handler {
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
}

// NewMetricsServer cria o servidor HTTP mínimo do worker e do notifier, com
// /metrics e /healthz.
func NewMetricsServer(addr string, reg *prometheus.Registry) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", MetricsHandler(reg))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`)) // falha de escrita: o cliente já foi embora
	})
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// Serve atende em ln até ctx ser cancelado e então faz o graceful shutdown,
// esperando as requisições em andamento por até shutdownTimeout.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener, log *slog.Logger, shutdownTimeout time.Duration) error {
	errCh := make(chan error, 1)
	go func() {
		log.Info("servidor HTTP ouvindo", "addr", ln.Addr().String())
		errCh <- srv.Serve(ln)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("servidor HTTP: %w", err)
	case <-ctx.Done():
	}

	log.Info("encerrando servidor HTTP", "addr", ln.Addr().String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("servidor HTTP: %w", err)
	}
	return nil
}

// metricsShutdownTimeout é o prazo para fechar o servidor de métricas depois
// que o serviço terminou.
const metricsShutdownTimeout = 5 * time.Second

// ServeMetricsWhile abre o servidor de métricas (/metrics e /healthz) em port
// e o mantém no ar enquanto run executa, inclusive durante o desligamento
// gracioso do serviço; depois fecha o servidor. Devolve os erros de ambos.
func ServeMetricsWhile(port int, reg *prometheus.Registry, log *slog.Logger, run func() error) error {
	addr := net.JoinHostPort("", strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("abrir porta de métricas %s: %w", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, NewMetricsServer(addr, reg), ln, log, metricsShutdownTimeout)
	}()
	runErr := run()
	cancel()
	return errors.Join(runErr, <-errCh)
}

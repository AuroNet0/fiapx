// Package observability reúne logs estruturados (slog), métricas Prometheus
// (registry próprio por serviço), o servidor HTTP de métricas e o modo
// "healthcheck" dos binários.
package observability

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// NewLogger cria um logger slog em JSON que escreve em w, com o nível
// informado (debug, info, warn ou error) e o atributo "service" em todas as
// linhas.
func NewLogger(w io.Writer, service, level string) (*slog.Logger, error) {
	lvl, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lvl})
	return slog.New(h).With(slog.String("service", service)), nil
}

// ParseLevel converte o texto do nível de log em slog.Level.
func ParseLevel(level string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("nível de log inválido: %q", level)
	}
}

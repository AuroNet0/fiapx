package httpapi

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AuroNet0/fiapx/internal/observability"
)

// requestLogger registra uma linha por requisição: método, rota (o padrão
// registrado, ex. /videos/:id), status e duração. Não registra cabeçalhos,
// corpo nem query string, para nunca expor senhas ou tokens.
func requestLogger(log *slog.Logger, skip ...string) gin.HandlerFunc {
	skipped := toSet(skip)
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := routeLabel(c)
		if skipped[route] {
			return
		}
		status := c.Writer.Status()
		level := slog.LevelInfo
		switch {
		case status >= 500:
			level = slog.LevelError
		case status >= 400:
			level = slog.LevelWarn
		}
		log.LogAttrs(c.Request.Context(), level, "requisição HTTP",
			slog.String("method", c.Request.Method),
			slog.String("route", route),
			slog.Int("status", status),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			slog.String("client_ip", c.ClientIP()),
		)
	}
}

// requestMetrics conta as requisições e mede a duração por método, rota e
// status. A rota é o padrão registrado (/videos/:id), nunca o path real:
// assim a cardinalidade não cresce com os IDs. Rotas inexistentes viram
// "(sem rota)".
func requestMetrics(m *observability.APIMetrics, skip ...string) gin.HandlerFunc {
	skipped := toSet(skip)
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := routeLabel(c)
		if skipped[route] {
			return
		}
		m.ObserveRequest(c.Request.Method, route, c.Writer.Status(), time.Since(start))
	}
}

func routeLabel(c *gin.Context) string {
	if route := c.FullPath(); route != "" {
		return route
	}
	return "(sem rota)"
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, i := range items {
		s[i] = true
	}
	return s
}

// recovery converte panics em 500 com erro genérico e registra o detalhe no
// log (em JSON, sem o dump de cabeçalhos do recovery padrão do Gin).
func recovery(log *slog.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, rec any) {
		log.Error("panic na requisição",
			"panic", fmt.Sprint(rec),
			"route", c.FullPath(),
			"stack", string(debug.Stack()),
		)
		writeError(c, http.StatusInternalServerError, msgInternal)
	})
}

package httpapi

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
)

// requestLogger registra uma linha por requisição: método, rota (o padrão
// registrado, ex. /videos/:id), status e duração. Não registra cabeçalhos,
// corpo nem query string, para nunca expor senhas ou tokens.
func requestLogger(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "(sem rota)"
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

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// maxJSONBody limita o tamanho dos corpos JSON.
const maxJSONBody = 1 << 20 // 1 MB

const msgInternal = "erro interno, tente novamente mais tarde"

type errorResponse struct {
	Error string `json:"error"`
}

// writeError responde no formato padrão {"error": "mensagem"}.
func writeError(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, errorResponse{Error: msg})
}

// bindJSON lê o corpo JSON (no máximo 1 MB, sem campos desconhecidos) em dst.
// Em caso de erro já responde 400/413 e devolve false.
func bindJSON(c *gin.Context, dst any) bool {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBody)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(c, http.StatusRequestEntityTooLarge, "corpo da requisição maior que 1 MB")
			return false
		}
		writeError(c, http.StatusBadRequest, "JSON inválido")
		return false
	}
	// Só um objeto JSON por requisição.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(c, http.StatusBadRequest, "JSON inválido")
		return false
	}
	return true
}

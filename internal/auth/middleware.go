package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TokenValidator valida um token de acesso.
type TokenValidator interface {
	Validate(token string) (Claims, error)
}

const (
	ctxUserID = "auth.user_id"
	ctxEmail  = "auth.email"
)

// Middleware exige "Authorization: Bearer <token>" válido. Em caso de falha
// responde 401 com {"error": "..."}; em caso de sucesso guarda o usuário no
// contexto (ver UserID e Email).
func Middleware(v TokenValidator) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			unauthorized(c, "token de acesso ausente")
			return
		}
		claims, err := v.Validate(token)
		if err != nil {
			unauthorized(c, "token de acesso inválido ou expirado")
			return
		}
		c.Set(ctxUserID, claims.UserID)
		c.Set(ctxEmail, claims.Email)
		c.Next()
	}
}

// UserID devolve o id do usuário autenticado (definido pelo Middleware).
func UserID(c *gin.Context) (uuid.UUID, bool) {
	v, ok := c.Get(ctxUserID)
	if !ok {
		return uuid.Nil, false
	}
	id, ok := v.(uuid.UUID)
	return id, ok && id != uuid.Nil
}

// Email devolve o e-mail do usuário autenticado (definido pelo Middleware).
func Email(c *gin.Context) (string, bool) {
	v, ok := c.Get(ctxEmail)
	if !ok {
		return "", false
	}
	email, ok := v.(string)
	return email, ok
}

func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func unauthorized(c *gin.Context, msg string) {
	c.Header("WWW-Authenticate", `Bearer realm="fiapx"`)
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": msg})
}

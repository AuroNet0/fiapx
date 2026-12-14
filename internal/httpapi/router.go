// Package httpapi monta o servidor HTTP da api: roteador Gin, middlewares,
// handlers de saúde e de autenticação.
package httpapi

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/AuroNet0/fiapx/internal/auth"
)

// AuthService são os casos de uso de autenticação usados pelos handlers.
type AuthService interface {
	Register(ctx context.Context, email, password string) (auth.User, error)
	Login(ctx context.Context, email, password string) (auth.Token, error)
}

// Pinger verifica se uma dependência (o banco) está respondendo.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps reúne as dependências do roteador.
type Deps struct {
	Log       *slog.Logger
	Auth      AuthService
	Validator auth.TokenValidator
	DB        Pinger
}

func (d Deps) validate() error {
	if d.Log == nil || d.Auth == nil || d.Validator == nil || d.DB == nil {
		return errors.New("httpapi: dependências nulas")
	}
	return nil
}

// NewRouter cria o handler HTTP da api.
func NewRouter(d Deps) (*gin.Engine, error) {
	if err := d.validate(); err != nil {
		return nil, err
	}
	gin.SetMode(gin.ReleaseMode)

	r := gin.New()
	// Sem proxy reverso confiável: o IP do cliente é o da conexão.
	if err := r.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	r.Use(requestLogger(d.Log), recovery(d.Log))
	r.NoRoute(func(c *gin.Context) { writeError(c, 404, "rota não encontrada") })
	r.HandleMethodNotAllowed = true
	r.NoMethod(func(c *gin.Context) { writeError(c, 405, "método não permitido") })

	h := &handlers{log: d.Log, auth: d.Auth, db: d.DB}

	r.GET("/healthz", h.healthz)
	r.GET("/readyz", h.readyz)

	r.POST("/auth/register", h.register)
	r.POST("/auth/login", h.login)

	protected := r.Group("/", auth.Middleware(d.Validator))
	protected.GET("/me", h.me)

	return r, nil
}

type handlers struct {
	log  *slog.Logger
	auth AuthService
	db   Pinger
}

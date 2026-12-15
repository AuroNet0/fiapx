// Package httpapi monta o servidor HTTP da api: roteador Gin, middlewares e
// handlers (saúde, autenticação e vídeos).
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AuroNet0/fiapx/internal/auth"
	"github.com/AuroNet0/fiapx/internal/observability"
)

// AuthService são os casos de uso de autenticação usados pelos handlers.
type AuthService interface {
	Register(ctx context.Context, email, password string) (auth.User, error)
	Login(ctx context.Context, email, password string) (auth.Token, error)
}

// Pinger verifica se uma dependência (banco, RabbitMQ) está respondendo.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps reúne as dependências do roteador.
type Deps struct {
	Log       *slog.Logger
	Auth      AuthService
	Validator auth.TokenValidator
	Videos    VideoService
	DB        Pinger
	Queue     Pinger
	// MaxUploadBytes é o tamanho máximo de um vídeo.
	MaxUploadBytes int64
	// UploadTimeout é o prazo estendido das requisições de upload/download.
	UploadTimeout time.Duration
	// Metrics recebe as métricas HTTP e de upload; MetricsHandler serve /metrics.
	Metrics        *observability.APIMetrics
	MetricsHandler http.Handler
}

func (d Deps) validate() error {
	if d.Log == nil || d.Auth == nil || d.Validator == nil || d.Videos == nil || d.DB == nil || d.Queue == nil || d.Metrics == nil || d.MetricsHandler == nil {
		return errors.New("httpapi: dependências nulas")
	}
	if d.MaxUploadBytes <= 0 || d.UploadTimeout <= 0 {
		return errors.New("httpapi: limite de upload e timeout devem ser maiores que zero")
	}
	return nil
}

// Rotas fora do log de requisições.
const (
	metricsPath = "/metrics"
	healthzPath = "/healthz"
)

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
	// /metrics fica fora do log e das métricas HTTP (o Prometheus consulta a cada
	// 5s); /healthz fica fora do log (healthcheck do compose).
	r.Use(
		requestMetrics(d.Metrics, metricsPath),
		requestLogger(d.Log, metricsPath, healthzPath),
		recovery(d.Log),
	)
	r.NoRoute(func(c *gin.Context) { writeError(c, http.StatusNotFound, "rota não encontrada") })
	r.HandleMethodNotAllowed = true
	r.NoMethod(func(c *gin.Context) { writeError(c, http.StatusMethodNotAllowed, "método não permitido") })

	h := &handlers{
		log:           d.Log,
		metrics:       d.Metrics,
		auth:          d.Auth,
		videos:        d.Videos,
		checks:        []check{{"banco de dados", d.DB}, {"RabbitMQ", d.Queue}},
		maxUpload:     d.MaxUploadBytes,
		uploadTimeout: d.UploadTimeout,
	}

	r.GET(metricsPath, gin.WrapH(d.MetricsHandler))
	r.GET(healthzPath, h.healthz)
	r.GET("/readyz", h.readyz)

	r.POST("/auth/register", h.register)
	r.POST("/auth/login", h.login)

	protected := r.Group("/", auth.Middleware(d.Validator))
	protected.GET("/me", h.me)
	protected.POST("/videos", h.uploadVideo)
	protected.GET("/videos", h.listVideos)
	protected.GET("/videos/:id", h.getVideo)
	protected.GET("/videos/:id/download", h.downloadVideo)

	return r, nil
}

type check struct {
	name string
	p    Pinger
}

type handlers struct {
	log           *slog.Logger
	metrics       *observability.APIMetrics
	auth          AuthService
	videos        VideoService
	checks        []check
	maxUpload     int64
	uploadTimeout time.Duration
}

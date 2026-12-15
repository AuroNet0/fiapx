// Comando api: API HTTP (cadastro/login, upload, listagem e download de vídeos).
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/AuroNet0/fiapx/internal/auth"
	"github.com/AuroNet0/fiapx/internal/config"
	"github.com/AuroNet0/fiapx/internal/httpapi"
	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/queue"
	"github.com/AuroNet0/fiapx/internal/repository"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/video"
)

const serviceName = "api"

func main() {
	if observability.IsHealthcheck(os.Args) {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", serviceName, err)
		os.Exit(1)
	}
}

// healthcheck é o modo "api healthcheck" usado pelo compose (a imagem
// distroless não tem curl/wget): consulta o /healthz da própria api.
func healthcheck() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		return 1
	}
	return observability.RunHealthcheck(cfg.HTTP.Port, os.Stderr)
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("carregar configuração: %w", err)
	}

	log, err := observability.NewLogger(os.Stdout, serviceName, cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("criar logger: %w", err)
	}

	if cfg.JWT.Secret == "" {
		return errors.New("JWT_SECRET não definido")
	}
	if cfg.UsesDevJWTSecret() {
		log.Warn("JWT_SECRET está com o valor de desenvolvimento; defina outro valor fora do ambiente local")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := repository.Connect(ctx, cfg.Database.URL, repository.DefaultConnectOptions, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	log.Info("conectado ao banco")

	publisher, err := queue.NewPublisher(ctx, cfg.RabbitMQ.URL, queue.DefaultConnectOptions, log)
	if err != nil {
		return err
	}
	defer func() {
		if err := publisher.Close(); err != nil {
			log.Warn("fechar conexão com o RabbitMQ", "error", err)
		}
	}()

	files, err := storage.NewLocal(cfg.Storage.DataDir)
	if err != nil {
		return err
	}

	jwtManager, err := auth.NewJWTManager(cfg.JWT.Secret, cfg.JWT.TTL, nil)
	if err != nil {
		return err
	}
	authService, err := auth.NewService(repository.NewUserRepository(pool), jwtManager, 0)
	if err != nil {
		return err
	}

	videoService, err := video.NewService(repository.NewVideoRepository(pool), files, publisher, log)
	if err != nil {
		return err
	}

	reg := observability.NewRegistry()

	router, err := httpapi.NewRouter(httpapi.Deps{
		Log:            log,
		Auth:           authService,
		Validator:      jwtManager,
		Videos:         videoService,
		DB:             pool,
		Queue:          publisher,
		MaxUploadBytes: cfg.HTTP.MaxUploadBytes,
		UploadTimeout:  cfg.HTTP.UploadTimeout,
		Metrics:        observability.NewAPIMetrics(reg),
		MetricsHandler: observability.MetricsHandler(reg),
	})
	if err != nil {
		return err
	}

	addr := net.JoinHostPort("", strconv.Itoa(cfg.HTTP.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("abrir porta %s: %w", addr, err)
	}
	if err := httpapi.Serve(ctx, httpapi.NewServer(addr, router), ln, log); err != nil {
		return err
	}
	log.Info("serviço encerrado")
	return nil
}

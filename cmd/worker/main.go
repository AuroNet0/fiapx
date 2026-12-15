// Comando worker: consome a fila video.process, extrai os frames dos vídeos
// com ffmpeg, gera o ZIP e atualiza o status. Escala com WORKER_CONCURRENCY
// (goroutines por instância) e com o número de réplicas.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/AuroNet0/fiapx/internal/config"
	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/processor"
	"github.com/AuroNet0/fiapx/internal/queue"
	"github.com/AuroNet0/fiapx/internal/repository"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/worker"
)

const serviceName = "worker"

func main() {
	if observability.IsHealthcheck(os.Args) {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", serviceName, err)
		os.Exit(1)
	}
}

// healthcheck é o modo "worker healthcheck" usado pelo compose: consulta o
// /healthz do servidor de métricas.
func healthcheck() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		return 1
	}
	return observability.RunHealthcheck(cfg.Metrics.Port, os.Stderr)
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
	// Identifica a réplica nos logs (no compose, o hostname é o id do container).
	if host, err := os.Hostname(); err == nil {
		log = log.With("instance", host)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := repository.Connect(ctx, cfg.Database.URL, repository.DefaultConnectOptions, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	files, err := storage.NewLocal(cfg.Storage.DataDir)
	if err != nil {
		return err
	}

	extractor, err := processor.NewFFmpegExtractor(cfg.Processor.FFmpegPath, cfg.Processor.FramesPerSecond, cfg.Processor.FFmpegTimeout, nil)
	if err != nil {
		return err
	}
	// Frames são temporários: ficam no disco local do container, não no volume.
	proc, err := processor.New(extractor, filepath.Join(os.TempDir(), "fiapx-frames"))
	if err != nil {
		return err
	}

	publisher, err := queue.NewPublisher(ctx, cfg.RabbitMQ.URL, queue.DefaultConnectOptions, log)
	if err != nil {
		return err
	}
	defer func() {
		if err := publisher.Close(); err != nil {
			log.Warn("fechar publisher", "error", err)
		}
	}()

	reg := observability.NewRegistry()
	handler, err := worker.NewHandler(repository.NewVideoRepository(pool), proc, files, publisher, log,
		observability.NewWorkerMetrics(reg), cfg.Worker.MaxDeliveryAttempts)
	if err != nil {
		return err
	}

	consumer, err := queue.NewConsumer(queue.ConsumerConfig{
		URL:             cfg.RabbitMQ.URL,
		Queue:           queue.QueueProcess,
		Concurrency:     cfg.Worker.Concurrency,
		ShutdownTimeout: cfg.Worker.ShutdownTimeout,
		Name:            "fiapx-worker",
	}, handler.Handle, log)
	if err != nil {
		return err
	}

	log.Info("worker iniciado",
		"concurrency", cfg.Worker.Concurrency,
		"max_attempts", cfg.Worker.MaxDeliveryAttempts,
		"fps", cfg.Processor.FramesPerSecond,
		"ffmpeg_timeout", cfg.Processor.FFmpegTimeout.String(),
		"shutdown_timeout", cfg.Worker.ShutdownTimeout.String(),
		"metrics_port", cfg.Metrics.Port,
	)
	// /metrics e /healthz ficam no ar até os jobs em andamento terminarem.
	if err := observability.ServeMetricsWhile(cfg.Metrics.Port, reg, log, func() error { return consumer.Run(ctx) }); err != nil {
		return err
	}
	log.Info("serviço encerrado")
	return nil
}

// Comando worker: consome a fila video.process e extrai os frames dos vídeos.
//
// Etapa 1: apenas carrega a configuração, inicia o logger e aguarda o sinal de
// encerramento. A lógica do serviço vem nas próximas etapas.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/AuroNet0/fiapx/internal/config"
	"github.com/AuroNet0/fiapx/internal/observability"
)

const serviceName = "worker"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", serviceName, err)
		os.Exit(1)
	}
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("serviço iniciado (placeholder)", "concurrency", cfg.Worker.Concurrency, "fps", cfg.Processor.FramesPerSecond, "ffmpeg_timeout", cfg.Processor.FFmpegTimeout.String())

	<-ctx.Done()
	log.Info("serviço encerrado")
	return nil
}

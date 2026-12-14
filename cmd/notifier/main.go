// Comando notifier: consome o evento video.failed e envia e-mail ao usuário.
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

const serviceName = "notifier"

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

	log.Info("serviço iniciado (placeholder)", "smtp_host", cfg.SMTP.Host, "smtp_port", cfg.SMTP.Port)

	<-ctx.Done()
	log.Info("serviço encerrado")
	return nil
}

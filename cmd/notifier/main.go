// Comando notifier: consome o evento video.failed e envia e-mail ao usuário
// (RF05). Não acessa o banco: o evento traz tudo que o e-mail precisa.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AuroNet0/fiapx/internal/config"
	"github.com/AuroNet0/fiapx/internal/notify"
	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/queue"
)

const serviceName = "notifier"

// shutdownTimeout cobre um envio em andamento (SMTP_TIMEOUT) mais um backoff;
// o stop_grace_period do compose é maior que ele.
const shutdownTimeout = 20 * time.Second

func main() {
	if observability.IsHealthcheck(os.Args) {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", serviceName, err)
		os.Exit(1)
	}
}

// healthcheck é o modo "notifier healthcheck" usado pelo compose (a imagem
// distroless não tem curl/wget): consulta o /healthz do servidor de métricas.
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sender, err := notify.NewSMTPSender(cfg.SMTP)
	if err != nil {
		return err
	}
	reg := observability.NewRegistry()
	handler, err := notify.NewHandler(sender, log, observability.NewNotifierMetrics(reg))
	if err != nil {
		return err
	}

	consumer, err := queue.NewConsumer(queue.ConsumerConfig{
		URL:             cfg.RabbitMQ.URL,
		Queue:           queue.QueueFailed,
		Concurrency:     cfg.Notifier.Concurrency,
		ShutdownTimeout: shutdownTimeout,
		Name:            "fiapx-notifier",
	}, handler.Handle, log)
	if err != nil {
		return err
	}

	log.Info("notifier iniciado",
		"concurrency", cfg.Notifier.Concurrency,
		"smtp_host", cfg.SMTP.Host,
		"smtp_port", cfg.SMTP.Port,
		"smtp_auth", cfg.SMTP.Username != "",
		"smtp_timeout", cfg.SMTP.Timeout.String(),
		"metrics_port", cfg.Metrics.Port,
	)
	if err := observability.ServeMetricsWhile(cfg.Metrics.Port, reg, log, func() error { return consumer.Run(ctx) }); err != nil {
		return err
	}
	log.Info("serviço encerrado")
	return nil
}

// Package config carrega a configuração dos serviços a partir de variáveis de
// ambiente, aplicando valores padrão adequados para desenvolvimento local.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config agrupa a configuração usada pelos serviços api, worker e notifier.
type Config struct {
	LogLevel  string
	HTTP      HTTPConfig
	Database  DatabaseConfig
	RabbitMQ  RabbitMQConfig
	Storage   StorageConfig
	Processor ProcessorConfig
	Worker    WorkerConfig
	JWT       JWTConfig
	SMTP      SMTPConfig
	Notifier  NotifierConfig
	Metrics   MetricsConfig
}

// HTTPConfig configura o servidor HTTP da api.
type HTTPConfig struct {
	Port int
	// MaxUploadBytes é o tamanho máximo de um vídeo enviado.
	MaxUploadBytes int64
	// UploadTimeout é o prazo de leitura/escrita estendido só para as
	// requisições de upload e download.
	UploadTimeout time.Duration
}

// DatabaseConfig configura a conexão com o PostgreSQL.
type DatabaseConfig struct {
	URL string
}

// RabbitMQConfig configura a conexão com o RabbitMQ.
type RabbitMQConfig struct {
	URL string
}

// StorageConfig configura onde os vídeos e ZIPs são gravados.
type StorageConfig struct {
	DataDir string
}

// ProcessorConfig configura a extração de frames.
type ProcessorConfig struct {
	FFmpegPath      string
	FramesPerSecond int
	FFmpegTimeout   time.Duration
}

// WorkerConfig configura o consumo da fila de processamento.
type WorkerConfig struct {
	Concurrency int
	// MaxDeliveryAttempts é o total de entregas de um job (1 + novas tentativas).
	// ATENÇÃO: anda junto com o x-delivery-limit da fila video.process em
	// deploy/rabbitmq/definitions.json, que deve ser MaxDeliveryAttempts - 1
	// (x-delivery-limit = 2 -> 3 entregas). O teste
	// TestDeliveryLimitMatchesConfig (internal/queue) verifica isso.
	MaxDeliveryAttempts int
	// ShutdownTimeout é quanto o worker espera os jobs em andamento no SIGTERM.
	ShutdownTimeout time.Duration
}

// JWTConfig configura a emissão e validação de tokens.
type JWTConfig struct {
	Secret string
	TTL    time.Duration
}

// SMTPConfig configura o envio de e-mails.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	// Timeout limita a conexão e a conversa SMTP inteira de um envio.
	Timeout time.Duration
}

// MetricsConfig configura o servidor de métricas (/metrics e /healthz) do
// worker e do notifier. A api expõe as métricas na própria porta HTTP.
type MetricsConfig struct {
	Port int
}

// NotifierConfig configura o consumo da fila video.failed.
type NotifierConfig struct {
	Concurrency int
}

// Valores padrão, pensados para rodar localmente com o docker-compose.
const (
	DefaultLogLevel          = "info"
	DefaultHTTPPort          = 8080
	DefaultMaxUploadBytes    = 500 << 20 // 500 MB
	DefaultUploadTimeout     = 15 * time.Minute
	DefaultDatabaseURL       = "postgres://fiapx:fiapx@localhost:5432/fiapx?sslmode=disable" //nolint:gosec // credencial do ambiente local de desenvolvimento (docker compose); fora dele vem de DATABASE_URL
	DefaultRabbitMQURL       = "amqp://guest:guest@localhost:5672/"                          //nolint:gosec // credencial padrão local do RabbitMQ; fora do ambiente local vem de RABBITMQ_URL
	DefaultDataDir           = "./data"
	DefaultFFmpegPath        = "ffmpeg"
	DefaultFramesPerSecond   = 1
	DefaultFFmpegTimeout     = 10 * time.Minute
	DefaultWorkerConcurrency = 2
	// DefaultMaxDeliveryAttempts anda junto com o x-delivery-limit (2) do
	// definitions.json.
	DefaultMaxDeliveryAttempts = 3
	DefaultWorkerShutdown      = 30 * time.Second
	// DevJWTSecret é o segredo usado no .env.example e no docker-compose,
	// apenas para desenvolvimento local. JWT_SECRET não tem valor padrão.
	DevJWTSecret               = "dev-secret-change-me"
	DefaultJWTTTL              = 24 * time.Hour
	DefaultSMTPHost            = "localhost"
	DefaultSMTPPort            = 1025
	DefaultSMTPFrom            = "FIAP X <noreply@fiapx.local>"
	DefaultSMTPTimeout         = 10 * time.Second
	DefaultNotifierConcurrency = 1
	DefaultMetricsPort         = 9100
)

// Load lê a configuração das variáveis de ambiente do processo.
func Load() (Config, error) {
	return load(os.LookupEnv)
}

type lookupFunc func(key string) (string, bool)

func load(lookup lookupFunc) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		LogLevel: r.string("LOG_LEVEL", DefaultLogLevel),
		HTTP: HTTPConfig{
			Port:           r.int("HTTP_PORT", DefaultHTTPPort),
			MaxUploadBytes: r.int64("MAX_UPLOAD_BYTES", DefaultMaxUploadBytes),
			UploadTimeout:  r.duration("UPLOAD_TIMEOUT", DefaultUploadTimeout),
		},
		Database: DatabaseConfig{
			URL: r.string("DATABASE_URL", DefaultDatabaseURL),
		},
		RabbitMQ: RabbitMQConfig{
			URL: r.string("RABBITMQ_URL", DefaultRabbitMQURL),
		},
		Storage: StorageConfig{
			DataDir: r.string("DATA_DIR", DefaultDataDir),
		},
		Processor: ProcessorConfig{
			FFmpegPath:      r.string("FFMPEG_PATH", DefaultFFmpegPath),
			FramesPerSecond: r.int("FRAMES_PER_SECOND", DefaultFramesPerSecond),
			FFmpegTimeout:   r.duration("FFMPEG_TIMEOUT", DefaultFFmpegTimeout),
		},
		Worker: WorkerConfig{
			Concurrency:         r.int("WORKER_CONCURRENCY", DefaultWorkerConcurrency),
			MaxDeliveryAttempts: r.int("MAX_DELIVERY_ATTEMPTS", DefaultMaxDeliveryAttempts),
			ShutdownTimeout:     r.duration("WORKER_SHUTDOWN_TIMEOUT", DefaultWorkerShutdown),
		},
		JWT: JWTConfig{
			Secret: r.string("JWT_SECRET", ""),
			TTL:    r.duration("JWT_TTL", DefaultJWTTTL),
		},
		SMTP: SMTPConfig{
			Host:     r.string("SMTP_HOST", DefaultSMTPHost),
			Port:     r.int("SMTP_PORT", DefaultSMTPPort),
			Username: r.string("SMTP_USERNAME", ""),
			Password: r.string("SMTP_PASSWORD", ""),
			From:     r.string("SMTP_FROM", DefaultSMTPFrom),
			Timeout:  r.duration("SMTP_TIMEOUT", DefaultSMTPTimeout),
		},
		Notifier: NotifierConfig{
			Concurrency: r.int("NOTIFIER_CONCURRENCY", DefaultNotifierConcurrency),
		},
		Metrics: MetricsConfig{
			Port: r.int("METRICS_PORT", DefaultMetricsPort),
		},
	}

	// Erros de conversão e de validação são reportados juntos.
	if err := errors.Join(append(r.errs, cfg.validate())...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	var errs []error

	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL inválido: %q (use debug, info, warn ou error)", c.LogLevel))
	}
	if !validPort(c.HTTP.Port) {
		errs = append(errs, fmt.Errorf("HTTP_PORT fora do intervalo 1-65535: %d", c.HTTP.Port))
	}
	if c.HTTP.MaxUploadBytes <= 0 {
		errs = append(errs, fmt.Errorf("MAX_UPLOAD_BYTES deve ser maior que zero: %d", c.HTTP.MaxUploadBytes))
	}
	if c.HTTP.UploadTimeout <= 0 {
		errs = append(errs, fmt.Errorf("UPLOAD_TIMEOUT deve ser maior que zero: %s", c.HTTP.UploadTimeout))
	}
	if !validPort(c.Metrics.Port) {
		errs = append(errs, fmt.Errorf("METRICS_PORT fora do intervalo 1-65535: %d", c.Metrics.Port))
	}
	if !validPort(c.SMTP.Port) {
		errs = append(errs, fmt.Errorf("SMTP_PORT fora do intervalo 1-65535: %d", c.SMTP.Port))
	}
	if c.SMTP.Timeout <= 0 {
		errs = append(errs, fmt.Errorf("SMTP_TIMEOUT deve ser maior que zero: %s", c.SMTP.Timeout))
	}
	if c.Notifier.Concurrency <= 0 {
		errs = append(errs, fmt.Errorf("NOTIFIER_CONCURRENCY deve ser maior que zero: %d", c.Notifier.Concurrency))
	}
	if c.Processor.FramesPerSecond <= 0 {
		errs = append(errs, fmt.Errorf("FRAMES_PER_SECOND deve ser maior que zero: %d", c.Processor.FramesPerSecond))
	}
	if c.Processor.FFmpegTimeout <= 0 {
		errs = append(errs, fmt.Errorf("FFMPEG_TIMEOUT deve ser maior que zero: %s", c.Processor.FFmpegTimeout))
	}
	if c.Worker.Concurrency <= 0 {
		errs = append(errs, fmt.Errorf("WORKER_CONCURRENCY deve ser maior que zero: %d", c.Worker.Concurrency))
	}
	if c.Worker.MaxDeliveryAttempts < 1 {
		errs = append(errs, fmt.Errorf("MAX_DELIVERY_ATTEMPTS deve ser maior que zero: %d", c.Worker.MaxDeliveryAttempts))
	}
	if c.Worker.ShutdownTimeout <= 0 {
		errs = append(errs, fmt.Errorf("WORKER_SHUTDOWN_TIMEOUT deve ser maior que zero: %s", c.Worker.ShutdownTimeout))
	}
	if c.JWT.TTL <= 0 {
		errs = append(errs, fmt.Errorf("JWT_TTL deve ser maior que zero: %s", c.JWT.TTL))
	}

	return errors.Join(errs...)
}

// UsesDevJWTSecret indica se o segredo JWT é o valor de desenvolvimento.
func (c Config) UsesDevJWTSecret() bool {
	return c.JWT.Secret == DevJWTSecret
}

func validPort(p int) bool {
	return p > 0 && p <= 65535
}

// reader lê variáveis acumulando erros de conversão, para que todos os
// problemas de configuração sejam reportados de uma vez.
type reader struct {
	lookup lookupFunc
	errs   []error
}

// raw devolve o valor da variável; vazia ou só com espaços conta como ausente.
func (r *reader) raw(key string) (string, bool) {
	v, ok := r.lookup(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
}

func (r *reader) string(key, def string) string {
	if v, ok := r.raw(key); ok {
		return v
	}
	return def
}

func (r *reader) int(key string, def int) int {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s deve ser um número inteiro: %q", key, v))
		return def
	}
	return n
}

func (r *reader) int64(key string, def int64) int64 {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s deve ser um número inteiro: %q", key, v))
		return def
	}
	return n
}

func (r *reader) duration(key string, def time.Duration) time.Duration {
	v, ok := r.raw(key)
	if !ok {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s deve ser uma duração (ex.: 30s, 10m): %q", key, v))
		return def
	}
	return d
}

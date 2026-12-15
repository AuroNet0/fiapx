package config

import (
	"strings"
	"testing"
	"time"
)

func envLookup(env map[string]string) lookupFunc {
	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(envLookup(nil))
	if err != nil {
		t.Fatalf("load() erro inesperado: %v", err)
	}

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"LogLevel", cfg.LogLevel, DefaultLogLevel},
		{"HTTP.Port", cfg.HTTP.Port, DefaultHTTPPort},
		{"HTTP.MaxUploadBytes", cfg.HTTP.MaxUploadBytes, int64(DefaultMaxUploadBytes)},
		{"HTTP.UploadTimeout", cfg.HTTP.UploadTimeout, DefaultUploadTimeout},
		{"Database.URL", cfg.Database.URL, DefaultDatabaseURL},
		{"RabbitMQ.URL", cfg.RabbitMQ.URL, DefaultRabbitMQURL},
		{"Storage.DataDir", cfg.Storage.DataDir, DefaultDataDir},
		{"Processor.FFmpegPath", cfg.Processor.FFmpegPath, DefaultFFmpegPath},
		{"Processor.FramesPerSecond", cfg.Processor.FramesPerSecond, DefaultFramesPerSecond},
		{"Processor.FFmpegTimeout", cfg.Processor.FFmpegTimeout, DefaultFFmpegTimeout},
		{"Worker.Concurrency", cfg.Worker.Concurrency, DefaultWorkerConcurrency},
		{"Worker.MaxDeliveryAttempts", cfg.Worker.MaxDeliveryAttempts, DefaultMaxDeliveryAttempts},
		{"Worker.ShutdownTimeout", cfg.Worker.ShutdownTimeout, DefaultWorkerShutdown},
		{"JWT.Secret", cfg.JWT.Secret, ""},
		{"JWT.TTL", cfg.JWT.TTL, DefaultJWTTTL},
		{"SMTP.Host", cfg.SMTP.Host, DefaultSMTPHost},
		{"SMTP.Port", cfg.SMTP.Port, DefaultSMTPPort},
		{"SMTP.Username", cfg.SMTP.Username, ""},
		{"SMTP.Password", cfg.SMTP.Password, ""},
		{"SMTP.From", cfg.SMTP.From, DefaultSMTPFrom},
		{"SMTP.Timeout", cfg.SMTP.Timeout, DefaultSMTPTimeout},
		{"Notifier.Concurrency", cfg.Notifier.Concurrency, DefaultNotifierConcurrency},
		{"Metrics.Port", cfg.Metrics.Port, DefaultMetricsPort},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, esperado %v", c.name, c.got, c.want)
		}
	}
	if cfg.UsesDevJWTSecret() {
		t.Error("UsesDevJWTSecret() = true sem JWT_SECRET definido")
	}
}

func TestUsesDevJWTSecret(t *testing.T) {
	cfg, err := load(envLookup(map[string]string{"JWT_SECRET": DevJWTSecret}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.UsesDevJWTSecret() {
		t.Error("UsesDevJWTSecret() = false, esperado true")
	}
}

func TestLoadFromEnv(t *testing.T) {
	env := map[string]string{
		"LOG_LEVEL":               "debug",
		"HTTP_PORT":               "9090",
		"MAX_UPLOAD_BYTES":        "1048576",
		"UPLOAD_TIMEOUT":          "5m",
		"DATABASE_URL":            "postgres://u:p@db:5432/x",
		"RABBITMQ_URL":            "amqp://u:p@mq:5672/",
		"DATA_DIR":                "/data",
		"FFMPEG_PATH":             "/usr/bin/ffmpeg",
		"FRAMES_PER_SECOND":       "2",
		"FFMPEG_TIMEOUT":          "90s",
		"WORKER_CONCURRENCY":      "4",
		"MAX_DELIVERY_ATTEMPTS":   "5",
		"WORKER_SHUTDOWN_TIMEOUT": "45s",
		"JWT_SECRET":              "segredo",
		"JWT_TTL":                 "1h",
		"SMTP_HOST":               "mailpit",
		"SMTP_PORT":               "2525",
		"SMTP_USERNAME":           "user",
		"SMTP_PASSWORD":           "pass",
		"SMTP_FROM":               "x@y.z",
		"SMTP_TIMEOUT":            "5s",
		"NOTIFIER_CONCURRENCY":    "3",
		"METRICS_PORT":            "9200",
	}

	cfg, err := load(envLookup(env))
	if err != nil {
		t.Fatalf("load() erro inesperado: %v", err)
	}

	want := Config{
		LogLevel:  "debug",
		HTTP:      HTTPConfig{Port: 9090, MaxUploadBytes: 1 << 20, UploadTimeout: 5 * time.Minute},
		Database:  DatabaseConfig{URL: "postgres://u:p@db:5432/x"},
		RabbitMQ:  RabbitMQConfig{URL: "amqp://u:p@mq:5672/"},
		Storage:   StorageConfig{DataDir: "/data"},
		Processor: ProcessorConfig{FFmpegPath: "/usr/bin/ffmpeg", FramesPerSecond: 2, FFmpegTimeout: 90 * time.Second},
		Worker:    WorkerConfig{Concurrency: 4, MaxDeliveryAttempts: 5, ShutdownTimeout: 45 * time.Second},
		JWT:       JWTConfig{Secret: "segredo", TTL: time.Hour},
		SMTP:      SMTPConfig{Host: "mailpit", Port: 2525, Username: "user", Password: "pass", From: "x@y.z", Timeout: 5 * time.Second},
		Notifier:  NotifierConfig{Concurrency: 3},
		Metrics:   MetricsConfig{Port: 9200},
	}
	if cfg != want {
		t.Errorf("load() =\n%+v\nesperado\n%+v", cfg, want)
	}
	if cfg.UsesDevJWTSecret() {
		t.Error("UsesDevJWTSecret() = true, esperado false")
	}
}

func TestLoadBlankValuesUseDefaults(t *testing.T) {
	cfg, err := load(envLookup(map[string]string{"HTTP_PORT": "  ", "DATA_DIR": ""}))
	if err != nil {
		t.Fatalf("load() erro inesperado: %v", err)
	}
	if cfg.HTTP.Port != DefaultHTTPPort || cfg.Storage.DataDir != DefaultDataDir {
		t.Errorf("valores vazios deveriam usar o padrão, obtido porta=%d dataDir=%q", cfg.HTTP.Port, cfg.Storage.DataDir)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantMsg string
	}{
		{"porta não numérica", map[string]string{"HTTP_PORT": "abc"}, "HTTP_PORT deve ser um número inteiro"},
		{"porta fora do intervalo", map[string]string{"HTTP_PORT": "70000"}, "HTTP_PORT fora do intervalo"},
		{"porta smtp zero", map[string]string{"SMTP_PORT": "0"}, "SMTP_PORT fora do intervalo"},
		{"porta de métricas inválida", map[string]string{"METRICS_PORT": "70000"}, "METRICS_PORT fora do intervalo"},
		{"timeout smtp zero", map[string]string{"SMTP_TIMEOUT": "0s"}, "SMTP_TIMEOUT deve ser maior que zero"},
		{"concorrência do notifier zero", map[string]string{"NOTIFIER_CONCURRENCY": "0"}, "NOTIFIER_CONCURRENCY deve ser maior que zero"},
		{"timeout inválido", map[string]string{"FFMPEG_TIMEOUT": "dez minutos"}, "FFMPEG_TIMEOUT deve ser uma duração"},
		{"timeout negativo", map[string]string{"FFMPEG_TIMEOUT": "-1s"}, "FFMPEG_TIMEOUT deve ser maior que zero"},
		{"fps zero", map[string]string{"FRAMES_PER_SECOND": "0"}, "FRAMES_PER_SECOND deve ser maior que zero"},
		{"concorrência negativa", map[string]string{"WORKER_CONCURRENCY": "-2"}, "WORKER_CONCURRENCY deve ser maior que zero"},
		{"tentativas zero", map[string]string{"MAX_DELIVERY_ATTEMPTS": "0"}, "MAX_DELIVERY_ATTEMPTS deve ser maior que zero"},
		{"shutdown zero", map[string]string{"WORKER_SHUTDOWN_TIMEOUT": "0s"}, "WORKER_SHUTDOWN_TIMEOUT deve ser maior que zero"},
		{"jwt ttl zero", map[string]string{"JWT_TTL": "0s"}, "JWT_TTL deve ser maior que zero"},
		{"log level inválido", map[string]string{"LOG_LEVEL": "verbose"}, "LOG_LEVEL inválido"},
		{"upload máximo não numérico", map[string]string{"MAX_UPLOAD_BYTES": "500MB"}, "MAX_UPLOAD_BYTES deve ser um número inteiro"},
		{"upload máximo zero", map[string]string{"MAX_UPLOAD_BYTES": "0"}, "MAX_UPLOAD_BYTES deve ser maior que zero"},
		{"upload timeout zero", map[string]string{"UPLOAD_TIMEOUT": "0s"}, "UPLOAD_TIMEOUT deve ser maior que zero"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := load(envLookup(tt.env))
			if err == nil {
				t.Fatal("load() deveria retornar erro")
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("erro = %q, esperado conter %q", err.Error(), tt.wantMsg)
			}
		})
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := load(envLookup(map[string]string{
		"HTTP_PORT":          "x",
		"WORKER_CONCURRENCY": "0",
	}))
	if err == nil {
		t.Fatal("load() deveria retornar erro")
	}
	for _, want := range []string{"HTTP_PORT", "WORKER_CONCURRENCY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("erro %q deveria mencionar %s", err.Error(), want)
		}
	}
}

func TestLoadUsesProcessEnv(t *testing.T) {
	t.Setenv("HTTP_PORT", "8181")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() erro inesperado: %v", err)
	}
	if cfg.HTTP.Port != 8181 {
		t.Errorf("HTTP.Port = %d, esperado 8181", cfg.HTTP.Port)
	}
}

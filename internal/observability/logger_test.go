package observability

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestParseLevel(t *testing.T) {
	tests := map[string]slog.Level{
		"debug": slog.LevelDebug,
		"INFO":  slog.LevelInfo,
		"":      slog.LevelInfo,
		" warn": slog.LevelWarn,
		"error": slog.LevelError,
	}
	for in, want := range tests {
		got, err := ParseLevel(in)
		if err != nil || got != want {
			t.Errorf("ParseLevel(%q) = %v, %v; esperado %v", in, got, err, want)
		}
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Error("ParseLevel(\"verbose\") deveria retornar erro")
	}
}

func TestNewLoggerWritesJSONWithService(t *testing.T) {
	var buf bytes.Buffer
	log, err := NewLogger(&buf, "api", "info")
	if err != nil {
		t.Fatal(err)
	}

	log.Debug("não deve aparecer")
	log.Info("ola", slog.Int("n", 1))

	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("saída não é uma única linha JSON: %v (%q)", err, buf.String())
	}
	if line["service"] != "api" || line["msg"] != "ola" || line["level"] != "INFO" || line["n"] != float64(1) {
		t.Errorf("linha de log inesperada: %v", line)
	}
}

func TestNewLoggerInvalidLevel(t *testing.T) {
	if _, err := NewLogger(&bytes.Buffer{}, "api", "verbose"); err == nil {
		t.Error("NewLogger() com nível inválido deveria retornar erro")
	}
}

package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestIsUniqueViolation(t *testing.T) {
	if !isUniqueViolation(fmt.Errorf("embrulhado: %w", &pgconn.PgError{Code: "23505"})) {
		t.Error("23505 deveria ser violação de unique")
	}
	if isUniqueViolation(&pgconn.PgError{Code: "23503"}) {
		t.Error("23503 (FK) não é violação de unique")
	}
	if isUniqueViolation(errors.New("outro")) || isUniqueViolation(nil) {
		t.Error("erros comuns não são violação de unique")
	}
}

func TestConnectInvalidURLHidesPassword(t *testing.T) {
	_, err := Connect(context.Background(), "postgres://u:senha-secreta@host:notaport/db", DefaultConnectOptions, discardLog)
	if err == nil {
		t.Fatal("URL inválida deveria falhar")
	}
	if strings.Contains(err.Error(), "senha-secreta") {
		t.Errorf("erro expõe a senha: %v", err)
	}
}

func TestConnectRetriesThenFails(t *testing.T) {
	start := time.Now()
	// Porta 1 em localhost: conexão recusada imediatamente.
	_, err := Connect(context.Background(), "postgres://u:p@127.0.0.1:1/db?connect_timeout=1",
		ConnectOptions{Attempts: 3, Delay: 20 * time.Millisecond}, discardLog)
	if err == nil || !strings.Contains(err.Error(), "3 tentativas") {
		t.Fatalf("erro = %v, esperado falha após 3 tentativas", err)
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Error("deveria esperar entre as tentativas")
	}
}

func TestConnectStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := Connect(ctx, "postgres://u:p@127.0.0.1:1/db?connect_timeout=1",
		ConnectOptions{Attempts: 100, Delay: time.Second}, discardLog)
	if err == nil {
		t.Fatal("deveria falhar com contexto cancelado")
	}
}

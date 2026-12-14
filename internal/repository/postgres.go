// Package repository implementa a persistência no PostgreSQL.
package repository

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ConnectOptions controla as tentativas de conexão na subida do serviço.
type ConnectOptions struct {
	Attempts int           // número máximo de tentativas (mínimo 1)
	Delay    time.Duration // espera entre tentativas
}

// DefaultConnectOptions dá ao Postgres cerca de 30 segundos para ficar pronto.
var DefaultConnectOptions = ConnectOptions{Attempts: 15, Delay: 2 * time.Second}

// Connect abre um pool de conexões e confirma com ping, tentando de novo
// enquanto o banco não responder. Erros na URL não são repetidos.
func Connect(ctx context.Context, url string, opts ConnectOptions, log *slog.Logger) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// Não inclui o erro original: ele pode conter a senha da URL.
		return nil, errors.New("DATABASE_URL inválida")
	}
	if opts.Attempts < 1 {
		opts.Attempts = 1
	}

	var lastErr error
	for attempt := 1; attempt <= opts.Attempts; attempt++ {
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err == nil {
			err = pool.Ping(ctx)
			if err == nil {
				return pool, nil
			}
			pool.Close()
		}
		lastErr = err
		if attempt == opts.Attempts {
			break
		}
		log.Warn("banco indisponível, tentando novamente",
			"attempt", attempt, "max_attempts", opts.Attempts, "error", err)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("conectar ao banco: %w", ctx.Err())
		case <-time.After(opts.Delay):
		}
	}
	return nil, fmt.Errorf("conectar ao banco após %d tentativas: %w", opts.Attempts, lastErr)
}

// uniqueViolation é o SQLSTATE de violação de restrição UNIQUE.
const uniqueViolation = "23505"

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

package repository

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/auth"
)

// TestUserRepositoryIntegration roda contra um PostgreSQL real com o schema de
// deploy/migrations. Defina TEST_DATABASE_URL para executar, ex.:
//
//	TEST_DATABASE_URL=postgres://fiapx:fiapx@localhost:5432/fiapx?sslmode=disable
func TestUserRepositoryIntegration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL não definida")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := Connect(ctx, url, ConnectOptions{Attempts: 1}, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	// t.Cleanup roda em ordem inversa: o usuário é apagado antes de fechar o pool.
	t.Cleanup(pool.Close)
	repo := NewUserRepository(pool)

	email := "it-" + uuid.NewString() + "@example.com"
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE email = $1", email); err != nil {
			t.Errorf("limpar usuário de teste: %v", err)
		}
	})

	created, err := repo.Create(ctx, email, "hash")
	if err != nil {
		t.Fatalf("Create() erro inesperado: %v", err)
	}
	if created.ID == uuid.Nil || created.Email != email || created.PasswordHash != "hash" || created.CreatedAt.IsZero() {
		t.Errorf("usuário criado = %+v", created)
	}

	if _, err := repo.Create(ctx, email, "outro"); !errors.Is(err, auth.ErrEmailTaken) {
		t.Errorf("e-mail duplicado: erro = %v, esperado auth.ErrEmailTaken", err)
	}

	got, err := repo.GetByEmail(ctx, email)
	if err != nil {
		t.Fatalf("GetByEmail() erro inesperado: %v", err)
	}
	if got.ID != created.ID || got.PasswordHash != "hash" {
		t.Errorf("GetByEmail() = %+v, esperado %+v", got, created)
	}

	if _, err := repo.GetByEmail(ctx, "nao-existe-"+uuid.NewString()+"@example.com"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Errorf("e-mail inexistente: erro = %v, esperado auth.ErrUserNotFound", err)
	}
}

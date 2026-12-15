package repository

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AuroNet0/fiapx/internal/video"
)

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL não definida")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := Connect(ctx, url, ConnectOptions{Attempts: 1}, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// newTestUser cria um usuário de teste, apagado (com seus vídeos, via
// ON DELETE CASCADE) ao fim do teste.
func newTestUser(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	u, err := NewUserRepository(pool).Create(context.Background(), "it-"+uuid.NewString()+"@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", u.ID); err != nil {
			t.Errorf("limpar usuário de teste: %v", err)
		}
	})
	return u.ID
}

func TestVideoRepositoryIntegration(t *testing.T) {
	pool := integrationPool(t)
	ctx := context.Background()
	repo := NewVideoRepository(pool)
	userA, userB := newTestUser(t, pool), newTestUser(t, pool)

	// Três vídeos do usuário A, criados em sequência.
	var ids []uuid.UUID
	for _, name := range []string{"a.mp4", "b.mkv", "c.webm"} {
		v, err := repo.Create(ctx, video.Video{ID: uuid.New(), UserID: userA, OriginalName: name, Status: video.StatusPending})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
		if v.Status != video.StatusPending || v.CreatedAt.IsZero() || v.Attempts != 0 || v.ZipPath != "" {
			t.Errorf("vídeo criado = %+v", v)
		}
		ids = append(ids, v.ID)
	}

	t.Run("listagem do mais recente para o mais antigo, com paginação", func(t *testing.T) {
		all, err := repo.ListByUser(ctx, userA, 10, 0)
		if err != nil || len(all) != 3 {
			t.Fatalf("ListByUser = %d vídeos, err %v", len(all), err)
		}
		if all[0].ID != ids[2] || all[2].ID != ids[0] {
			t.Errorf("ordem inesperada: %v", []uuid.UUID{all[0].ID, all[1].ID, all[2].ID})
		}
		page, err := repo.ListByUser(ctx, userA, 1, 1)
		if err != nil || len(page) != 1 || page[0].ID != ids[1] {
			t.Errorf("página (1,1) = %+v, err %v", page, err)
		}
		other, err := repo.ListByUser(ctx, userB, 10, 0)
		if err != nil || len(other) != 0 {
			t.Errorf("usuário B deveria ter 0 vídeos: %d, err %v", len(other), err)
		}
	})

	t.Run("busca restrita ao dono", func(t *testing.T) {
		if _, err := repo.GetByIDAndUser(ctx, ids[0], userA); err != nil {
			t.Errorf("dono: %v", err)
		}
		if _, err := repo.GetByIDAndUser(ctx, ids[0], userB); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("outro usuário: erro = %v, esperado ErrNotFound", err)
		}
		if _, err := repo.GetByID(ctx, uuid.New()); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("inexistente: erro = %v", err)
		}
	})

	t.Run("ciclo de status do worker", func(t *testing.T) {
		id := ids[0]
		v, err := repo.MarkProcessing(ctx, id)
		if err != nil || v.Status != video.StatusProcessing || v.Attempts != 1 {
			t.Fatalf("MarkProcessing = %+v, %v", v, err)
		}
		if !v.UpdatedAt.After(v.CreatedAt) && !v.UpdatedAt.Equal(v.CreatedAt) {
			t.Errorf("updated_at não atualizado")
		}
		v, err = repo.MarkProcessing(ctx, id) // nova tentativa transitória: ainda PROCESSANDO
		if err != nil || v.Attempts != 2 || v.ErrorMessage != "" {
			t.Fatalf("segunda tentativa = %+v, %v", v, err)
		}
		if err := repo.MarkCompleted(ctx, id, 12, "outputs/x.zip"); err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetByID(ctx, id)
		if err != nil || got.Status != video.StatusCompleted || got.FrameCount != 12 || got.ZipPath != "outputs/x.zip" {
			t.Fatalf("após MarkCompleted = %+v, %v", got, err)
		}
		// Idempotência: CONCLUIDO não volta para PROCESSANDO.
		if _, err := repo.MarkProcessing(ctx, id); !errors.Is(err, video.ErrAlreadyFinished) {
			t.Errorf("MarkProcessing em CONCLUIDO: erro = %v", err)
		}
	})

	t.Run("vídeo em ERRO não é reprocessado", func(t *testing.T) {
		id := ids[1]
		if _, err := repo.MarkProcessing(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := repo.MarkFailed(ctx, id, "não foi possível processar"); err != nil {
			t.Fatal(err)
		}
		v, err := repo.MarkProcessing(ctx, id)
		if !errors.Is(err, video.ErrAlreadyFinished) || v.Status != video.StatusFailed {
			t.Errorf("MarkProcessing em ERRO = %+v, %v; esperado ErrAlreadyFinished", v, err)
		}
		got, err := repo.GetByID(ctx, id)
		if err != nil || got.Status != video.StatusFailed || got.Attempts != 1 || got.ErrorMessage != "não foi possível processar" {
			t.Errorf("vídeo em ERRO foi alterado: %+v, %v", got, err)
		}
	})

	t.Run("vídeo com e-mail do dono", func(t *testing.T) {
		v, email, err := repo.GetWithOwnerEmail(ctx, ids[1])
		if err != nil {
			t.Fatal(err)
		}
		if v.ID != ids[1] || v.OriginalName != "b.mkv" || !strings.HasPrefix(email, "it-") {
			t.Errorf("GetWithOwnerEmail = %+v, %q", v, email)
		}
	})

	t.Run("inexistente", func(t *testing.T) {
		missing := uuid.New()
		if _, _, err := repo.GetWithOwnerEmail(ctx, missing); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("GetWithOwnerEmail: %v", err)
		}
		if _, err := repo.MarkProcessing(ctx, missing); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("MarkProcessing: %v", err)
		}
		if err := repo.MarkCompleted(ctx, missing, 1, "x"); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("MarkCompleted: %v", err)
		}
		if err := repo.MarkFailed(ctx, missing, "x"); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("MarkFailed: %v", err)
		}
		if err := repo.Delete(ctx, missing); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("Delete: %v", err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		if err := repo.Delete(ctx, ids[2]); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.GetByID(ctx, ids[2]); !errors.Is(err, video.ErrNotFound) {
			t.Errorf("após Delete: %v", err)
		}
	})

	t.Run("status inválido é barrado pelo CHECK", func(t *testing.T) {
		_, err := repo.Create(ctx, video.Video{ID: uuid.New(), UserID: userA, OriginalName: "x.mp4", Status: "INVALIDO"})
		if err == nil {
			t.Error("status fora do CHECK deveria falhar")
		}
	})
}

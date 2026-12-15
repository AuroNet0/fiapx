package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AuroNet0/fiapx/internal/video"
)

// VideoRepository persiste vídeos na tabela videos.
type VideoRepository struct {
	pool *pgxpool.Pool
}

var _ video.Store = (*VideoRepository)(nil)

// NewVideoRepository cria o repositório.
func NewVideoRepository(pool *pgxpool.Pool) *VideoRepository {
	return &VideoRepository{pool: pool}
}

const videoColumns = `id, user_id, original_name, status, frame_count,
	COALESCE(zip_path, ''), COALESCE(error_message, ''), attempts, created_at, updated_at`

func scanVideo(row pgx.Row) (video.Video, error) {
	var v video.Video
	var status string
	err := row.Scan(&v.ID, &v.UserID, &v.OriginalName, &status, &v.FrameCount,
		&v.ZipPath, &v.ErrorMessage, &v.Attempts, &v.CreatedAt, &v.UpdatedAt)
	v.Status = video.Status(status)
	return v, err
}

// Create insere o vídeo (id, usuário, nome e status) e devolve o registro.
func (r *VideoRepository) Create(ctx context.Context, v video.Video) (video.Video, error) {
	const q = `INSERT INTO videos (id, user_id, original_name, status)
	           VALUES ($1, $2, $3, $4) RETURNING ` + videoColumns
	created, err := scanVideo(r.pool.QueryRow(ctx, q, v.ID, v.UserID, v.OriginalName, string(v.Status)))
	if err != nil {
		return video.Video{}, fmt.Errorf("inserir vídeo: %w", err)
	}
	return created, nil
}

// Delete remove o vídeo. Inexistente: video.ErrNotFound.
func (r *VideoRepository) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM videos WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("remover vídeo: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return video.ErrNotFound
	}
	return nil
}

// ListByUser lista os vídeos do usuário, do mais recente para o mais antigo.
func (r *VideoRepository) ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]video.Video, error) {
	const q = `SELECT ` + videoColumns + ` FROM videos
	           WHERE user_id = $1
	           ORDER BY created_at DESC, id DESC
	           LIMIT $2 OFFSET $3`
	rows, err := r.pool.Query(ctx, q, userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listar vídeos: %w", err)
	}
	videos, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (video.Video, error) {
		return scanVideo(row)
	})
	if err != nil {
		return nil, fmt.Errorf("ler vídeos: %w", err)
	}
	return videos, nil
}

// GetByIDAndUser busca um vídeo do usuário. De outro usuário ou inexistente:
// video.ErrNotFound.
func (r *VideoRepository) GetByIDAndUser(ctx context.Context, id, userID uuid.UUID) (video.Video, error) {
	const q = `SELECT ` + videoColumns + ` FROM videos WHERE id = $1 AND user_id = $2`
	return r.getOne(ctx, q, id, userID)
}

// GetByID busca um vídeo pelo id (uso do worker). Inexistente: video.ErrNotFound.
func (r *VideoRepository) GetByID(ctx context.Context, id uuid.UUID) (video.Video, error) {
	const q = `SELECT ` + videoColumns + ` FROM videos WHERE id = $1`
	return r.getOne(ctx, q, id)
}

func (r *VideoRepository) getOne(ctx context.Context, q string, args ...any) (video.Video, error) {
	v, err := scanVideo(r.pool.QueryRow(ctx, q, args...))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return video.Video{}, video.ErrNotFound
		}
		return video.Video{}, fmt.Errorf("buscar vídeo: %w", err)
	}
	return v, nil
}

// MarkProcessing muda o status para PROCESSANDO e incrementa attempts.
// Vídeo em estado final (CONCLUIDO ou ERRO) não é alterado:
// video.ErrAlreadyFinished. Em uma nova tentativa transitória o status ainda
// é PROCESSANDO, então ela segue normalmente.
// Inexistente: video.ErrNotFound.
func (r *VideoRepository) MarkProcessing(ctx context.Context, id uuid.UUID) (video.Video, error) {
	const q = `UPDATE videos
	           SET status = 'PROCESSANDO', attempts = attempts + 1, error_message = NULL, updated_at = now()
	           WHERE id = $1 AND status NOT IN ('CONCLUIDO', 'ERRO')
	           RETURNING ` + videoColumns
	v, err := scanVideo(r.pool.QueryRow(ctx, q, id))
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return video.Video{}, fmt.Errorf("marcar PROCESSANDO: %w", err)
	}
	// Nenhuma linha: ou não existe, ou já está em estado final.
	current, getErr := r.GetByID(ctx, id)
	if getErr != nil {
		return video.Video{}, getErr
	}
	if current.Status == video.StatusCompleted || current.Status == video.StatusFailed {
		return current, video.ErrAlreadyFinished
	}
	return video.Video{}, fmt.Errorf("marcar PROCESSANDO: status inesperado %s", current.Status)
}

// MarkCompleted registra o sucesso: CONCLUIDO, quantidade de frames e ZIP.
func (r *VideoRepository) MarkCompleted(ctx context.Context, id uuid.UUID, frameCount int, zipPath string) error {
	const q = `UPDATE videos
	           SET status = 'CONCLUIDO', frame_count = $2, zip_path = $3, error_message = NULL, updated_at = now()
	           WHERE id = $1`
	return r.execOne(ctx, "marcar CONCLUIDO", q, id, frameCount, zipPath)
}

// MarkFailed registra a falha: ERRO e a mensagem amigável ao usuário.
func (r *VideoRepository) MarkFailed(ctx context.Context, id uuid.UUID, message string) error {
	const q = `UPDATE videos
	           SET status = 'ERRO', error_message = $2, updated_at = now()
	           WHERE id = $1`
	return r.execOne(ctx, "marcar ERRO", q, id, message)
}

func (r *VideoRepository) execOne(ctx context.Context, op, q string, args ...any) error {
	tag, err := r.pool.Exec(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if tag.RowsAffected() == 0 {
		return video.ErrNotFound
	}
	return nil
}

// GetWithOwnerEmail busca o vídeo e o e-mail do dono (JOIN users), usado pelo
// worker para montar o evento video.failed. Inexistente: video.ErrNotFound.
func (r *VideoRepository) GetWithOwnerEmail(ctx context.Context, id uuid.UUID) (video.Video, string, error) {
	const q = `SELECT v.id, v.user_id, v.original_name, v.status, v.frame_count,
	                  COALESCE(v.zip_path, ''), COALESCE(v.error_message, ''), v.attempts,
	                  v.created_at, v.updated_at, u.email
	           FROM videos v
	           JOIN users u ON u.id = v.user_id
	           WHERE v.id = $1`
	var v video.Video
	var status, email string
	err := r.pool.QueryRow(ctx, q, id).Scan(&v.ID, &v.UserID, &v.OriginalName, &status, &v.FrameCount,
		&v.ZipPath, &v.ErrorMessage, &v.Attempts, &v.CreatedAt, &v.UpdatedAt, &email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return video.Video{}, "", video.ErrNotFound
		}
		return video.Video{}, "", fmt.Errorf("buscar vídeo e dono: %w", err)
	}
	v.Status = video.Status(status)
	return v, email, nil
}

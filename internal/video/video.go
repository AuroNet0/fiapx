// Package video contém o domínio de vídeos (entidade, status e regras) e o
// serviço de aplicação usado pela api.
package video

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/storage"
)

// Status do processamento: PENDENTE -> PROCESSANDO -> CONCLUIDO | ERRO.
type Status string

const (
	StatusPending    Status = "PENDENTE"
	StatusProcessing Status = "PROCESSANDO"
	StatusCompleted  Status = "CONCLUIDO"
	StatusFailed     Status = "ERRO"
)

// Video é um vídeo enviado por um usuário.
type Video struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	OriginalName string
	Status       Status
	FrameCount   int
	ZipPath      string // relativo ao DATA_DIR; vazio enquanto não CONCLUIDO
	// ErrorMessage é uma mensagem amigável, exibida ao usuário. Detalhes
	// técnicos (ex.: saída do ffmpeg) vão só para o log, nunca para cá.
	ErrorMessage string
	Attempts     int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Ext devolve a extensão (minúscula) do nome original, ex.: ".mp4".
func (v Video) Ext() string {
	return strings.ToLower(filepath.Ext(v.OriginalName))
}

// UploadPath é o caminho relativo do arquivo enviado no storage.
func (v Video) UploadPath() string {
	return storage.UploadPath(v.ID, v.Ext())
}

// Erros de domínio.
var (
	ErrNotFound = errors.New("vídeo não encontrado")
	// ErrAlreadyFinished: o vídeo já está em um estado final (CONCLUIDO ou ERRO)
	// e não deve ser processado de novo.
	ErrAlreadyFinished     = errors.New("vídeo já finalizado")
	ErrNotReady            = errors.New("o vídeo ainda não foi processado")
	ErrUnsupportedFormat   = errors.New("formato de arquivo não suportado. Use: " + strings.Join(AllowedExtensions(), ", "))
	ErrInvalidContent      = errors.New("o conteúdo do arquivo não é um vídeo válido")
	ErrTooLarge            = errors.New("arquivo maior que o limite permitido")
	ErrQueueUnavailable    = errors.New("serviço temporariamente indisponível, tente novamente")
	ErrInvalidPagination   = errors.New("parâmetros de paginação inválidos")
	ErrMissingOriginalName = errors.New("nome do arquivo ausente")
)

// Store persiste vídeos (implementado em internal/repository).
type Store interface {
	Create(ctx context.Context, v Video) (Video, error)
	Delete(ctx context.Context, id uuid.UUID) error
	ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]Video, error)
	GetByIDAndUser(ctx context.Context, id, userID uuid.UUID) (Video, error)
}

// FileStorage guarda os arquivos (implementado em internal/storage).
type FileStorage interface {
	Save(rel string, r io.Reader) (int64, error)
	Open(rel string) (storage.File, error)
	Remove(rel string) error
}

// JobPublisher publica o job de processamento e só retorna sucesso após a
// confirmação do broker (implementado em internal/queue).
type JobPublisher interface {
	PublishProcess(ctx context.Context, videoID uuid.UUID) error
}

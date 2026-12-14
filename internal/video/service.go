package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/storage"
)

// Paginação da listagem.
const (
	DefaultListLimit = 20
	MaxListLimit     = 100
)

// Service implementa os casos de uso de vídeo da api.
type Service struct {
	store     Store
	files     FileStorage
	publisher JobPublisher
	log       *slog.Logger
	newID     func() uuid.UUID
}

// NewService cria o serviço.
func NewService(store Store, files FileStorage, publisher JobPublisher, log *slog.Logger) (*Service, error) {
	if store == nil || files == nil || publisher == nil || log == nil {
		return nil, errors.New("video: dependências nulas")
	}
	return &Service{store: store, files: files, publisher: publisher, log: log, newID: uuid.New}, nil
}

// Upload recebe um vídeo e agenda o processamento. A ordem das operações
// garante que nenhuma requisição aceita (202) se perca:
//
//  1. grava o arquivo;
//  2. insere o registro PENDENTE;
//  3. publica o job e espera a confirmação do broker;
//  4. só então devolve o vídeo.
//
// Se a publicação falha, o registro e o arquivo são removidos e o erro é
// ErrQueueUnavailable (o cliente deve tentar de novo). Se o insert falha, o
// arquivo é removido.
func (s *Service) Upload(ctx context.Context, userID uuid.UUID, originalName string, r io.Reader) (Video, error) {
	if userID == uuid.Nil {
		return Video{}, errors.New("video: usuário ausente")
	}
	name := sanitizeName(originalName)
	if name == "" {
		return Video{}, ErrMissingOriginalName
	}
	if !validExtension(name) {
		return Video{}, ErrUnsupportedFormat
	}

	head := make([]byte, sniffLen)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Video{}, fmt.Errorf("ler início do arquivo: %w", err)
	}
	head = head[:n]
	if !isVideoContent(head) {
		return Video{}, ErrInvalidContent
	}

	v := Video{ID: s.newID(), UserID: userID, OriginalName: name, Status: StatusPending}
	rel := v.UploadPath()

	// 1. arquivo
	if _, err := s.files.Save(rel, io.MultiReader(bytes.NewReader(head), r)); err != nil {
		return Video{}, fmt.Errorf("salvar arquivo: %w", err)
	}

	// A limpeza não pode ser interrompida se o cliente desconectar.
	cleanupCtx := context.WithoutCancel(ctx)

	// 2. registro
	created, err := s.store.Create(ctx, v)
	if err != nil {
		s.removeFile(rel, v.ID)
		return Video{}, fmt.Errorf("inserir vídeo: %w", err)
	}

	// 3. fila (com confirmação)
	if err := s.publisher.PublishProcess(ctx, v.ID); err != nil {
		s.log.Error("falha ao publicar job; desfazendo upload", "video_id", v.ID, "error", err)
		if delErr := s.store.Delete(cleanupCtx, v.ID); delErr != nil {
			s.log.Error("falha ao remover registro após erro na fila", "video_id", v.ID, "error", delErr)
		}
		s.removeFile(rel, v.ID)
		return Video{}, fmt.Errorf("%w: %v", ErrQueueUnavailable, err)
	}

	return created, nil
}

func (s *Service) removeFile(rel string, id uuid.UUID) {
	if err := s.files.Remove(rel); err != nil {
		s.log.Error("falha ao remover arquivo órfão", "video_id", id, "path", rel, "error", err)
	}
}

// Page é uma página da listagem de vídeos.
type Page struct {
	Items  []Video
	Limit  int
	Offset int
}

// List devolve os vídeos do usuário, do mais recente para o mais antigo.
// limit 0 usa o padrão (20); acima de 100 é limitado a 100.
func (s *Service) List(ctx context.Context, userID uuid.UUID, limit, offset int) (Page, error) {
	if limit < 0 || offset < 0 {
		return Page{}, ErrInvalidPagination
	}
	if limit == 0 {
		limit = DefaultListLimit
	}
	limit = min(limit, MaxListLimit)
	videos, err := s.store.ListByUser(ctx, userID, limit, offset)
	if err != nil {
		return Page{}, fmt.Errorf("listar vídeos: %w", err)
	}
	return Page{Items: videos, Limit: limit, Offset: offset}, nil
}

// Get devolve um vídeo do usuário. Vídeo de outro usuário: ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Video, error) {
	v, err := s.store.GetByIDAndUser(ctx, id, userID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Video{}, ErrNotFound
		}
		return Video{}, fmt.Errorf("buscar vídeo: %w", err)
	}
	return v, nil
}

// OpenZip abre o ZIP de frames de um vídeo CONCLUIDO do usuário.
// Outros status: ErrNotReady. O chamador fecha o arquivo.
func (s *Service) OpenZip(ctx context.Context, userID, id uuid.UUID) (Video, storage.File, error) {
	v, err := s.Get(ctx, userID, id)
	if err != nil {
		return Video{}, nil, err
	}
	if v.Status != StatusCompleted {
		return Video{}, nil, ErrNotReady
	}
	if v.ZipPath == "" {
		return Video{}, nil, fmt.Errorf("vídeo %s CONCLUIDO sem zip_path", v.ID)
	}
	f, err := s.files.Open(v.ZipPath)
	if err != nil {
		return Video{}, nil, fmt.Errorf("abrir ZIP: %w", err)
	}
	return v, f, nil
}

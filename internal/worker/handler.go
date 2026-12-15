// Package worker contém o processamento de um job da fila video.process:
// extração de frames, geração do ZIP, atualização de status, retry e
// notificação de falha.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/processor"
	"github.com/AuroNet0/fiapx/internal/queue"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/video"
)

// Mensagens exibidas ao usuário (banco e evento). Detalhes técnicos vão só
// para o log.
const (
	MsgInvalidVideo     = "Não foi possível processar o vídeo. Verifique se o arquivo é um vídeo válido."
	MsgTemporaryFailure = "Falha temporária no processamento. Tente enviar novamente."
)

// Store é o que o worker usa do repositório de vídeos.
type Store interface {
	MarkProcessing(ctx context.Context, id uuid.UUID) (video.Video, error)
	MarkCompleted(ctx context.Context, id uuid.UUID, frameCount int, zipPath string) error
	MarkFailed(ctx context.Context, id uuid.UUID, message string) error
	GetWithOwnerEmail(ctx context.Context, id uuid.UUID) (video.Video, string, error)
}

// Processor extrai os frames e gera o ZIP.
type Processor interface {
	Process(ctx context.Context, jobID uuid.UUID, videoPath, zipPath string) (processor.Result, error)
}

// Files resolve caminhos do storage e remove arquivos.
type Files interface {
	Resolve(rel string) (string, error)
	Remove(rel string) error
}

// EventPublisher publica o evento video.failed.
type EventPublisher interface {
	PublishFailed(ctx context.Context, m queue.FailedMessage) error
}

// Handler processa os jobs.
type Handler struct {
	store       Store
	proc        Processor
	files       Files
	events      EventPublisher
	log         *slog.Logger
	metrics     *observability.WorkerMetrics
	maxAttempts int
	now         func() time.Time
}

// NewHandler cria o handler. maxAttempts é o total de entregas de um job e
// deve bater com o x-delivery-limit da fila (limit = maxAttempts - 1).
func NewHandler(store Store, proc Processor, files Files, events EventPublisher, log *slog.Logger, metrics *observability.WorkerMetrics, maxAttempts int) (*Handler, error) {
	if store == nil || proc == nil || files == nil || events == nil || log == nil || metrics == nil {
		return nil, errors.New("worker: dependências nulas")
	}
	if maxAttempts < 1 {
		return nil, fmt.Errorf("worker: maxAttempts deve ser maior que zero: %d", maxAttempts)
	}
	return &Handler{store: store, proc: proc, files: files, events: events, log: log, metrics: metrics, maxAttempts: maxAttempts, now: time.Now}, nil
}

// IsPermanent indica se o erro é do próprio vídeo (repetir não adianta).
func IsPermanent(err error) bool {
	return errors.Is(err, processor.ErrExtraction) || errors.Is(err, processor.ErrNoFrames)
}

// Handle processa uma entrega. Fluxo:
//
//	mensagem inválida       -> Reject (DLQ)
//	vídeo inexistente       -> Ack
//	já CONCLUIDO ou ERRO    -> Ack (idempotência: sem reprocessar nem 2º e-mail)
//	sucesso                 -> CONCLUIDO, apaga o upload, Ack
//	erro permanente         -> video.failed + ERRO, apaga o upload, Ack
//	erro transitório        -> Retry; na última tentativa: video.failed + ERRO,
//	                           apaga o upload, Reject (DLQ)
//	falha ao registrar/notificar o ERRO -> Retry (não perde a notificação)
func (h *Handler) Handle(ctx context.Context, d queue.Delivery) {
	done := h.metrics.JobStarted()
	defer done()
	start := h.now()
	attempt := d.Attempt()

	msg, err := queue.DecodeProcessMessage(d.Body())
	if err != nil {
		h.log.Error("mensagem inválida; enviando para a DLQ", "attempt", attempt, "error", err)
		h.metrics.Job(observability.JobRejected)
		h.settle(h.log, "reject", d.Reject)
		return
	}
	log := h.log.With("video_id", msg.VideoID, "attempt", attempt, "max_attempts", h.maxAttempts)
	log.Info("job recebido")

	v, err := h.store.MarkProcessing(ctx, msg.VideoID)
	switch {
	case errors.Is(err, video.ErrNotFound):
		log.Warn("vídeo inexistente; descartando o job")
		h.metrics.Job(observability.JobNotFound)
		h.settle(log, "ack", d.Ack)
		return
	case errors.Is(err, video.ErrAlreadyFinished):
		log.Info("vídeo já finalizado; mensagem duplicada ignorada", "status", v.Status)
		h.metrics.Job(observability.JobDuplicate)
		h.settle(log, "ack", d.Ack)
		return
	case err != nil:
		h.handleFailure(ctx, log, d, msg.VideoID, attempt, start, fmt.Errorf("marcar PROCESSANDO: %w", err))
		return
	}

	frames, err := h.process(ctx, v)
	if err != nil {
		h.handleFailure(ctx, log, d, v.ID, attempt, start, err)
		return
	}

	h.removeUpload(log, v)
	h.settle(log, "ack", d.Ack)
	h.metrics.Job(observability.JobSuccess)
	h.metrics.Processed(true, h.now().Sub(start))
	h.metrics.Frames(frames)
	log.Info("job concluído", "frames", frames, "duration_ms", h.since(start))
}

func (h *Handler) process(ctx context.Context, v video.Video) (int, error) {
	videoPath, err := h.files.Resolve(v.UploadPath())
	if err != nil {
		return 0, fmt.Errorf("resolver caminho do vídeo: %w", err)
	}
	zipRel := storage.OutputPath(v.ID)
	zipPath, err := h.files.Resolve(zipRel)
	if err != nil {
		return 0, fmt.Errorf("resolver caminho do ZIP: %w", err)
	}
	res, err := h.proc.Process(ctx, v.ID, videoPath, zipPath)
	if err != nil {
		return 0, err
	}
	if err := h.store.MarkCompleted(ctx, v.ID, res.FrameCount, zipRel); err != nil {
		return 0, fmt.Errorf("marcar CONCLUIDO: %w", err)
	}
	return res.FrameCount, nil
}

func (h *Handler) handleFailure(ctx context.Context, log *slog.Logger, d queue.Delivery, id uuid.UUID, attempt int, start time.Time, techErr error) {
	log = log.With("duration_ms", h.since(start))

	if ctx.Err() != nil {
		// Desligamento: sem ack, a mensagem volta para a fila quando o canal
		// fechar, e outra instância processa.
		log.Warn("job interrompido pelo desligamento; a mensagem voltará para a fila", "error", techErr)
		h.metrics.Job(observability.JobInterrupted)
		return
	}

	h.metrics.Processed(false, h.now().Sub(start))

	if IsPermanent(techErr) {
		log.Warn("vídeo inválido (erro permanente); sem novas tentativas", "error", techErr)
		if err := h.fail(ctx, log, id, MsgInvalidVideo); err != nil {
			log.Error("falha ao registrar o ERRO ou notificar; devolvendo para a fila", "error", err)
			h.metrics.Job(observability.JobRetry)
			h.settle(log, "retry", d.Retry)
			return
		}
		h.metrics.Job(observability.JobInvalidVideo)
		h.settle(log, "ack", d.Ack)
		return
	}

	if attempt < h.maxAttempts {
		log.Warn("falha temporária; o job será tentado de novo", "error", techErr, "next_attempt", attempt+1)
		h.metrics.Job(observability.JobRetry)
		h.settle(log, "retry", d.Retry)
		return
	}

	log.Error("falha temporária na última tentativa; marcando ERRO e enviando para a DLQ", "error", techErr)
	if err := h.fail(ctx, log, id, MsgTemporaryFailure); err != nil {
		// Na última tentativa o broker manda para a DLQ mesmo com requeue.
		log.Error("falha ao registrar o ERRO ou notificar; devolvendo para a fila", "error", err)
		h.metrics.Job(observability.JobRetry)
		h.settle(log, "retry", d.Retry)
		return
	}
	h.metrics.Job(observability.JobFailed)
	h.settle(log, "reject", d.Reject)
}

// fail publica video.failed, marca ERRO com a mensagem amigável e apaga o
// upload. Só a remoção do arquivo é tolerante a erro.
//
// A ordem importa: ERRO é um estado final (MarkProcessing o ignora), então o
// evento é publicado ANTES de marcar ERRO. Se a publicação falhar, o vídeo
// continua PROCESSANDO e a nova entrega tenta de novo, sem perder o e-mail.
// O caso raro inverso (evento publicado e falha ao marcar ERRO) pode gerar um
// e-mail repetido: preferimos duplicar a perder a notificação.
func (h *Handler) fail(ctx context.Context, log *slog.Logger, id uuid.UUID, userMsg string) error {
	v, email, err := h.store.GetWithOwnerEmail(ctx, id)
	if err != nil {
		return fmt.Errorf("buscar dono do vídeo: %w", err)
	}
	if err := h.events.PublishFailed(ctx, queue.FailedMessage{
		VideoID:      v.ID,
		UserEmail:    email,
		OriginalName: v.OriginalName,
		Error:        userMsg,
		FailedAt:     h.now(),
	}); err != nil {
		return fmt.Errorf("publicar video.failed: %w", err)
	}
	if err := h.store.MarkFailed(ctx, id, userMsg); err != nil {
		return fmt.Errorf("marcar ERRO: %w", err)
	}
	log.Info("evento video.failed publicado e vídeo marcado como ERRO")
	h.removeUpload(log, v)
	return nil
}

func (h *Handler) removeUpload(log *slog.Logger, v video.Video) {
	if err := h.files.Remove(v.UploadPath()); err != nil {
		log.Warn("não foi possível apagar o vídeo enviado", "path", v.UploadPath(), "error", err)
	}
}

func (h *Handler) settle(log *slog.Logger, action string, fn func() error) {
	if err := fn(); err != nil {
		log.Error("falha ao confirmar a mensagem no broker", "action", action, "error", err)
	}
}

func (h *Handler) since(start time.Time) int64 {
	return h.now().Sub(start).Milliseconds()
}

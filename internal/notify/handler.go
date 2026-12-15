package notify

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/queue"
)

// RetryBackoffStep é a espera antes de devolver o evento para a fila após uma
// falha no SMTP: 2s x tentativa (2s, 4s, 6s...).
const RetryBackoffStep = 2 * time.Second

// Handler consome o evento video.failed e envia o e-mail ao usuário. Não
// acessa o banco: tudo que precisa vem no evento.
type Handler struct {
	sender  Sender
	log     *slog.Logger
	metrics *observability.NotifierMetrics
	backoff func(attempt int) time.Duration
	now     func() time.Time
}

// NewHandler cria o handler.
func NewHandler(sender Sender, log *slog.Logger, metrics *observability.NotifierMetrics) (*Handler, error) {
	if sender == nil || log == nil || metrics == nil {
		return nil, errors.New("notify: dependências nulas")
	}
	return &Handler{sender: sender, log: log, metrics: metrics, backoff: Backoff, now: time.Now}, nil
}

// Backoff devolve a espera antes da próxima tentativa.
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	return time.Duration(attempt) * RetryBackoffStep
}

// Handle processa uma entrega:
//
//	evento ou e-mail inválido -> Reject (video.failed.dlq)
//	envio ok                  -> Ack
//	falha no SMTP             -> espera o backoff e Retry; ao esgotar o
//	                             x-delivery-limit o broker manda para a DLQ
func (h *Handler) Handle(ctx context.Context, d queue.Delivery) {
	start := h.now()
	attempt := d.Attempt()

	ev, err := queue.DecodeFailedMessage(d.Body())
	if err != nil {
		h.log.Error("evento inválido; enviando para a DLQ", "attempt", attempt, "error", err)
		h.metrics.Email(observability.EmailInvalid)
		h.settle(h.log, "reject", d.Reject)
		return
	}
	// O corpo do e-mail e o endereço do usuário não vão para o log.
	log := h.log.With("video_id", ev.VideoID, "attempt", attempt)

	msg, err := FailedVideoEmail(ev)
	if err != nil {
		log.Error("e-mail do destinatário inválido; enviando para a DLQ", "error", err)
		h.metrics.Email(observability.EmailInvalid)
		h.settle(log, "reject", d.Reject)
		return
	}

	if err := h.sender.Send(ctx, msg); err != nil {
		if errors.Is(err, ErrInvalidRecipient) {
			log.Error("e-mail do destinatário inválido; enviando para a DLQ", "error", err)
			h.metrics.Email(observability.EmailInvalid)
			h.settle(log, "reject", d.Reject)
			return
		}
		wait := h.backoff(attempt)
		log.Warn("falha ao enviar o e-mail; nova tentativa após o backoff",
			"error", err, "retry_in", wait.String(), "duration_ms", h.since(start))
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			// Desligamento: sem ack, o evento volta para a fila ao fechar o canal.
			log.Warn("desligando durante o backoff; o evento voltará para a fila")
			return
		case <-t.C:
		}
		h.metrics.Email(observability.EmailRetry)
		h.settle(log, "retry", d.Retry)
		return
	}

	log.Info("e-mail de falha enviado", "duration_ms", h.since(start))
	h.metrics.Email(observability.EmailSent)
	h.settle(log, "ack", d.Ack)
}

func (h *Handler) settle(log *slog.Logger, action string, fn func() error) {
	if err := fn(); err != nil {
		log.Error("falha ao confirmar a mensagem no broker", "action", action, "error", err)
	}
}

func (h *Handler) since(start time.Time) int64 {
	return h.now().Sub(start).Milliseconds()
}

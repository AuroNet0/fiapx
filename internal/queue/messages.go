// Package queue integra a aplicação ao RabbitMQ: topologia (nomes de
// exchanges, filas e routing keys), formato das mensagens e o publisher.
// A topologia é criada pelo broker a partir de deploy/rabbitmq/definitions.json.
package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Topologia compartilhada por api, worker e notifier.
const (
	ExchangeVideo     = "video"
	RoutingKeyProcess = "video.process"
	RoutingKeyFailed  = "video.failed"
	QueueProcess      = "video.process"
	QueueFailed       = "video.failed"
	QueueProcessDLQ   = "video.process.dlq"
	QueueFailedDLQ    = "video.failed.dlq"
	ExchangeDLX       = "video.dlx"

	contentTypeJSON = "application/json"
)

// ProcessMessage é o job de processamento publicado em video.process.
type ProcessMessage struct {
	VideoID uuid.UUID `json:"video_id"`
}

// NewProcessPublishing monta a mensagem AMQP do job: JSON, persistente e com
// message_id = video_id (útil para rastrear e deduplicar).
func NewProcessPublishing(videoID uuid.UUID, now time.Time) (amqp.Publishing, error) {
	if videoID == uuid.Nil {
		return amqp.Publishing{}, errors.New("queue: video_id vazio")
	}
	body, err := json.Marshal(ProcessMessage{VideoID: videoID})
	if err != nil {
		return amqp.Publishing{}, fmt.Errorf("queue: serializar mensagem: %w", err)
	}
	return amqp.Publishing{
		ContentType:  contentTypeJSON,
		DeliveryMode: amqp.Persistent,
		MessageId:    videoID.String(),
		Timestamp:    now.UTC(),
		Type:         QueueProcess,
		Body:         body,
	}, nil
}

// DecodeProcessMessage lê o corpo de um job de processamento.
func DecodeProcessMessage(body []byte) (ProcessMessage, error) {
	var m ProcessMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return ProcessMessage{}, fmt.Errorf("queue: mensagem inválida: %w", err)
	}
	if m.VideoID == uuid.Nil {
		return ProcessMessage{}, errors.New("queue: mensagem sem video_id")
	}
	return m, nil
}

// FailedMessage é o evento publicado em video.failed quando um vídeo termina
// em ERRO. Traz tudo que o notifier precisa, sem acessar o banco. Error é a
// mensagem amigável ao usuário (nunca a saída técnica do ffmpeg).
type FailedMessage struct {
	VideoID      uuid.UUID `json:"video_id"`
	UserEmail    string    `json:"user_email"`
	OriginalName string    `json:"original_name"`
	Error        string    `json:"error"`
	FailedAt     time.Time `json:"failed_at"`
}

func (m FailedMessage) validate() error {
	if m.VideoID == uuid.Nil {
		return errors.New("queue: evento sem video_id")
	}
	if m.UserEmail == "" {
		return errors.New("queue: evento sem user_email")
	}
	return nil
}

// NewFailedPublishing monta a mensagem AMQP do evento video.failed.
func NewFailedPublishing(m FailedMessage) (amqp.Publishing, error) {
	if err := m.validate(); err != nil {
		return amqp.Publishing{}, err
	}
	m.FailedAt = m.FailedAt.UTC()
	body, err := json.Marshal(m)
	if err != nil {
		return amqp.Publishing{}, fmt.Errorf("queue: serializar evento: %w", err)
	}
	return amqp.Publishing{
		ContentType:  contentTypeJSON,
		DeliveryMode: amqp.Persistent,
		MessageId:    m.VideoID.String(),
		Timestamp:    m.FailedAt,
		Type:         QueueFailed,
		Body:         body,
	}, nil
}

// DecodeFailedMessage lê o corpo de um evento video.failed.
func DecodeFailedMessage(body []byte) (FailedMessage, error) {
	var m FailedMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return FailedMessage{}, fmt.Errorf("queue: evento inválido: %w", err)
	}
	if err := m.validate(); err != nil {
		return FailedMessage{}, err
	}
	return m, nil
}

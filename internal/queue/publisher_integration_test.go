package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// TestPublisherIntegration roda contra um RabbitMQ real. Usa uma exchange e
// uma fila temporárias (não toca em video.process). Defina TEST_RABBITMQ_URL,
// ex.: amqp://fiapx:fiapx@localhost:5672/
func TestPublisherIntegration(t *testing.T) {
	url := os.Getenv("TEST_RABBITMQ_URL")
	if url == "" {
		t.Skip("TEST_RABBITMQ_URL não definida")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	admin, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ach, err := admin.Channel()
	if err != nil {
		t.Fatal(err)
	}

	exchange := "test.video." + uuid.NewString()
	if err := ach.ExchangeDeclare(exchange, "direct", false, true, false, false, nil); err != nil {
		t.Fatal(err)
	}
	q, err := ach.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ach.QueueBind(q.Name, RoutingKeyProcess, exchange, false, nil); err != nil {
		t.Fatal(err)
	}

	p, err := NewPublisher(ctx, url, ConnectOptions{Attempts: 1}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.exchange = exchange

	t.Run("publica com confirmação e propriedades corretas", func(t *testing.T) {
		id := uuid.New()
		if err := p.PublishProcess(ctx, id); err != nil {
			t.Fatalf("PublishProcess() erro: %v", err)
		}
		d := getOne(t, ach, q.Name)
		if d.MessageId != id.String() || d.ContentType != "application/json" || d.DeliveryMode != amqp.Persistent {
			t.Errorf("propriedades = id:%s ct:%s mode:%d", d.MessageId, d.ContentType, d.DeliveryMode)
		}
		if m, err := DecodeProcessMessage(d.Body); err != nil || m.VideoID != id {
			t.Errorf("corpo = %s (%v)", d.Body, err)
		}
	})

	t.Run("publica o evento video.failed", func(t *testing.T) {
		if err := ach.QueueBind(q.Name, RoutingKeyFailed, exchange, false, nil); err != nil {
			t.Fatal(err)
		}
		ev := FailedMessage{VideoID: uuid.New(), UserEmail: "a@b.com", OriginalName: "v.mp4", Error: "falhou", FailedAt: time.Now()}
		if err := p.PublishFailed(ctx, ev); err != nil {
			t.Fatalf("PublishFailed() erro: %v", err)
		}
		d := getOne(t, ach, q.Name)
		got, err := DecodeFailedMessage(d.Body)
		if err != nil || got.VideoID != ev.VideoID || got.UserEmail != "a@b.com" || d.RoutingKey != RoutingKeyFailed {
			t.Errorf("evento = %+v (rk %s), err %v", got, d.RoutingKey, err)
		}
	})

	t.Run("mensagem sem fila de destino é erro", func(t *testing.T) {
		msg, err := NewProcessPublishing(uuid.New(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := p.publish(ctx, "sem.fila", msg); !errors.Is(err, ErrUnroutable) {
			t.Errorf("erro = %v, esperado ErrUnroutable", err)
		}
	})

	t.Run("reconecta após a conexão cair", func(t *testing.T) {
		p.mu.Lock()
		if err := p.conn.Close(); err != nil {
			t.Fatal(err)
		}
		p.mu.Unlock()
		if err := p.Ping(ctx); err != nil {
			t.Fatalf("Ping() deveria reconectar: %v", err)
		}
		if err := p.PublishProcess(ctx, uuid.New()); err != nil {
			t.Fatalf("PublishProcess() após reconexão: %v", err)
		}
		getOne(t, ach, q.Name)
	})

	t.Run("recupera após erro de canal", func(t *testing.T) {
		p.exchange = "exchange.inexistente." + uuid.NewString()
		if err := p.PublishProcess(ctx, uuid.New()); err == nil {
			t.Error("publicar em exchange inexistente deveria falhar")
		}
		p.exchange = exchange
		if err := p.PublishProcess(ctx, uuid.New()); err != nil {
			t.Fatalf("PublishProcess() após erro de canal: %v", err)
		}
		getOne(t, ach, q.Name)
	})

	t.Run("publisher fechado", func(t *testing.T) {
		p2, err := NewPublisher(ctx, url, ConnectOptions{Attempts: 1}, log)
		if err != nil {
			t.Fatal(err)
		}
		if err := p2.Close(); err != nil {
			t.Fatal(err)
		}
		if err := p2.PublishProcess(ctx, uuid.New()); err == nil {
			t.Error("publicar com publisher fechado deveria falhar")
		}
	})
}

func TestNewPublisherUnreachable(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, err := NewPublisher(context.Background(), "amqp://u:p@127.0.0.1:1/",
		ConnectOptions{Attempts: 2, Delay: 10 * time.Millisecond}, log)
	if err == nil {
		t.Fatal("deveria falhar com broker inacessível")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewPublisher(ctx, "amqp://u:p@127.0.0.1:1/", ConnectOptions{Attempts: 5, Delay: time.Second}, log); !errors.Is(err, context.Canceled) {
		t.Errorf("erro = %v, esperado context.Canceled", err)
	}
}

func getOne(t *testing.T, ch *amqp.Channel, queue string) amqp.Delivery {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d, ok, err := ch.Get(queue, true)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return d
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("nenhuma mensagem recebida")
	return amqp.Delivery{}
}

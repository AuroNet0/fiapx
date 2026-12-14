package queue

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func TestAttemptFromHeaders(t *testing.T) {
	tests := []struct {
		name string
		h    amqp.Table
		want int
	}{
		{"sem headers (primeira entrega)", nil, 1},
		{"sem x-delivery-count", amqp.Table{"outro": "x"}, 1},
		{"int64 0", amqp.Table{"x-delivery-count": int64(0)}, 1},
		{"int64 1 (segunda entrega)", amqp.Table{"x-delivery-count": int64(1)}, 2},
		{"int64 2 (terceira entrega)", amqp.Table{"x-delivery-count": int64(2)}, 3},
		{"int32", amqp.Table{"x-delivery-count": int32(4)}, 5},
		{"int16", amqp.Table{"x-delivery-count": int16(1)}, 2},
		{"int8", amqp.Table{"x-delivery-count": int8(1)}, 2},
		{"int", amqp.Table{"x-delivery-count": 1}, 2},
		{"uint8", amqp.Table{"x-delivery-count": uint8(1)}, 2},
		{"uint16", amqp.Table{"x-delivery-count": uint16(1)}, 2},
		{"uint32", amqp.Table{"x-delivery-count": uint32(1)}, 2},
		{"tipo inesperado", amqp.Table{"x-delivery-count": "2"}, 1},
		{"negativo", amqp.Table{"x-delivery-count": int64(-1)}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AttemptFromHeaders(tt.h); got != tt.want {
				t.Errorf("AttemptFromHeaders(%v) = %d, esperado %d", tt.h, got, tt.want)
			}
			if got := (amqpDelivery{amqp.Delivery{Headers: tt.h}}).Attempt(); got != tt.want {
				t.Errorf("Delivery.Attempt() = %d, esperado %d", got, tt.want)
			}
		})
	}
}

func TestNewConsumerValidation(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	noop := func(context.Context, Delivery) {}
	ok := ConsumerConfig{URL: "amqp://x", Queue: "q", Concurrency: 1}

	if _, err := NewConsumer(ConsumerConfig{Queue: "q", Concurrency: 1}, noop, log); err == nil {
		t.Error("sem URL deveria falhar")
	}
	if _, err := NewConsumer(ok, nil, log); err == nil {
		t.Error("sem handler deveria falhar")
	}
	bad := ok
	bad.Concurrency = 0
	if _, err := NewConsumer(bad, noop, log); err == nil {
		t.Error("concorrência zero deveria falhar")
	}
	c, err := NewConsumer(ok, noop, log)
	if err != nil {
		t.Fatal(err)
	}
	if c.cfg.ShutdownTimeout <= 0 || c.cfg.MinBackoff <= 0 || c.cfg.MaxBackoff < c.cfg.MinBackoff || c.cfg.Name == "" {
		t.Errorf("padrões não aplicados: %+v", c.cfg)
	}
}

func TestConsumerRunStopsWhileBrokerIsDown(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := NewConsumer(ConsumerConfig{URL: "amqp://u:p@127.0.0.1:1/", Queue: "q", Concurrency: 1,
		MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond}, func(context.Context, Delivery) {}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := c.Run(ctx); err != nil {
		t.Errorf("Run() deveria encerrar sem erro no cancelamento: %v", err)
	}
}

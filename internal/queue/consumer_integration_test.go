package queue

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// TestConsumerIntegration usa uma fila quorum temporária para verificar ack
// manual, nova entrega com x-delivery-count e o desligamento gracioso.
// Defina TEST_RABBITMQ_URL para executar.
func TestConsumerIntegration(t *testing.T) {
	url := os.Getenv("TEST_RABBITMQ_URL")
	if url == "" {
		t.Skip("TEST_RABBITMQ_URL não definida")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	admin, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ach, err := admin.Channel()
	if err != nil {
		t.Fatal(err)
	}
	queueName := "test.consumer." + uuid.NewString()
	if _, err := ach.QueueDeclare(queueName, true, false, false, false, amqp.Table{"x-queue-type": "quorum"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := ach.QueueDelete(queueName, false, false, false); err != nil {
			t.Errorf("remover fila de teste: %v", err)
		}
	})

	publish := func(body string) {
		t.Helper()
		if err := ach.PublishWithContext(context.Background(), "", queueName, false, false,
			amqp.Publishing{Body: []byte(body), DeliveryMode: amqp.Persistent}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	attempts := map[string][]int{}
	done := make(chan struct{}, 10)
	handler := func(_ context.Context, d Delivery) {
		body := string(d.Body())
		mu.Lock()
		attempts[body] = append(attempts[body], d.Attempt())
		n := len(attempts[body])
		mu.Unlock()
		if body == "retry" && n == 1 {
			if err := d.Retry(); err != nil {
				t.Errorf("Retry: %v", err)
			}
			return
		}
		if err := d.Ack(); err != nil {
			t.Errorf("Ack: %v", err)
		}
		done <- struct{}{}
	}

	c, err := NewConsumer(ConsumerConfig{URL: url, Queue: queueName, Concurrency: 2, ShutdownTimeout: 5 * time.Second}, handler, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- c.Run(ctx) }()

	publish("ok")
	publish("retry")
	for range 2 {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("mensagens não processadas a tempo")
		}
	}

	mu.Lock()
	if got := attempts["ok"]; len(got) != 1 || got[0] != 1 {
		t.Errorf("tentativas de 'ok' = %v, esperado [1]", got)
	}
	if got := attempts["retry"]; len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("tentativas de 'retry' = %v, esperado [1 2] (x-delivery-count)", got)
	}
	mu.Unlock()

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Errorf("Run() = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run() não encerrou após o cancelamento")
	}

	q, err := ach.QueueDeclarePassive(queueName, true, false, false, false, amqp.Table{"x-queue-type": "quorum"})
	if err != nil {
		t.Fatal(err)
	}
	if q.Messages != 0 {
		t.Errorf("fila deveria estar vazia, tem %d", q.Messages)
	}
}

// TestConsumerRetryRespectsDeliveryLimit reproduz a topologia de
// video.process (quorum, x-delivery-limit 2, DLX): um handler que sempre pede
// Retry precisa ver as tentativas 1, 2 e 3 e a mensagem precisa acabar na DLQ.
// Protege contra a regressão em que basic.nack não contava como tentativa.
func TestConsumerRetryRespectsDeliveryLimit(t *testing.T) {
	url := os.Getenv("TEST_RABBITMQ_URL")
	if url == "" {
		t.Skip("TEST_RABBITMQ_URL não definida")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	admin, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ach, err := admin.Channel()
	if err != nil {
		t.Fatal(err)
	}

	suffix := uuid.NewString()
	dlx, dlq, queueName := "test.dlx."+suffix, "test.dlq."+suffix, "test.limit."+suffix
	if err := ach.ExchangeDeclare(dlx, "fanout", false, true, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ach.QueueDeclare(dlq, false, true, true, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := ach.QueueBind(dlq, "", dlx, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ach.QueueDeclare(queueName, true, false, false, false, amqp.Table{
		"x-queue-type": "quorum", "x-delivery-limit": 2, "x-dead-letter-exchange": dlx,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = ach.QueueDelete(queueName, false, false, false) })

	var mu sync.Mutex
	var attempts []int
	handler := func(_ context.Context, d Delivery) {
		mu.Lock()
		attempts = append(attempts, d.Attempt())
		mu.Unlock()
		if err := d.Retry(); err != nil {
			t.Errorf("Retry: %v", err)
		}
	}
	c, err := NewConsumer(ConsumerConfig{URL: url, Queue: queueName, Concurrency: 1}, handler, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = c.Run(ctx) }()

	if err := ach.PublishWithContext(context.Background(), "", queueName, false, false,
		amqp.Publishing{Body: []byte("sempre-falha"), DeliveryMode: amqp.Persistent}); err != nil {
		t.Fatal(err)
	}
	dead := getOne(t, ach, dlq)
	if string(dead.Body) != "sempre-falha" {
		t.Errorf("DLQ recebeu %q", dead.Body)
	}
	time.Sleep(200 * time.Millisecond) // nenhuma entrega extra deve ocorrer
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 3 || attempts[0] != 1 || attempts[1] != 2 || attempts[2] != 3 {
		t.Errorf("tentativas = %v, esperado [1 2 3] e depois DLQ", attempts)
	}
}

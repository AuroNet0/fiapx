package queue

import (
	"errors"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

// fakeAck registra as chamadas que o amqp.Delivery faz ao canal.
type fakeAck struct {
	calls []string
	err   error
}

func (f *fakeAck) Ack(tag uint64, multiple bool) error {
	f.calls = append(f.calls, callName("ack", tag, multiple, false))
	return f.err
}

func (f *fakeAck) Nack(tag uint64, multiple, requeue bool) error {
	f.calls = append(f.calls, callName("nack", tag, multiple, requeue))
	return f.err
}

func (f *fakeAck) Reject(tag uint64, requeue bool) error {
	f.calls = append(f.calls, callName("reject", tag, false, requeue))
	return f.err
}

func callName(op string, tag uint64, multiple, requeue bool) string {
	s := op
	if tag != 7 {
		s += "(tag errada)"
	}
	if multiple {
		s += "+multiple"
	}
	if requeue {
		s += "+requeue"
	}
	return s
}

func TestAMQPDeliveryAdapter(t *testing.T) {
	tests := []struct {
		name string
		do   func(Delivery) error
		want string
	}{
		{"Ack confirma só esta mensagem", Delivery.Ack, "ack"},
		// Regressão: Retry precisa ser basic.reject com requeue. basic.nack com
		// requeue não conta tentativa no RabbitMQ 4.x e o job repetia para sempre.
		{"Retry é reject com requeue", Delivery.Retry, "reject+requeue"},
		{"Reject vai para a DLQ (sem requeue)", Delivery.Reject, "reject"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ack := &fakeAck{}
			d := amqpDelivery{d: amqp.Delivery{Acknowledger: ack, DeliveryTag: 7}}
			if err := tt.do(d); err != nil {
				t.Fatal(err)
			}
			if len(ack.calls) != 1 || ack.calls[0] != tt.want {
				t.Errorf("chamadas = %v, esperado [%s]", ack.calls, tt.want)
			}
		})
	}
}

func TestAMQPDeliveryBodyAttemptAndErrors(t *testing.T) {
	ackErr := errors.New("canal fechado")
	d := amqpDelivery{d: amqp.Delivery{
		Acknowledger: &fakeAck{err: ackErr},
		DeliveryTag:  7,
		Body:         []byte(`{"video_id":"x"}`),
		Headers:      amqp.Table{"x-delivery-count": int64(2)},
	}}
	if string(d.Body()) != `{"video_id":"x"}` {
		t.Errorf("Body = %q", d.Body())
	}
	if d.Attempt() != 3 {
		t.Errorf("Attempt = %d, esperado 3", d.Attempt())
	}
	for name, fn := range map[string]func() error{"ack": d.Ack, "retry": d.Retry, "reject": d.Reject} {
		if err := fn(); !errors.Is(err, ackErr) {
			t.Errorf("%s: erro = %v, esperado o erro do canal", name, err)
		}
	}
}

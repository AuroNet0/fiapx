package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/observability/obstest"
	"github.com/AuroNet0/fiapx/internal/queue"
)

type fakeDelivery struct {
	body    []byte
	attempt int
	actions []string
	ackErr  error
}

func (d *fakeDelivery) Body() []byte  { return d.body }
func (d *fakeDelivery) Attempt() int  { return d.attempt }
func (d *fakeDelivery) Ack() error    { d.actions = append(d.actions, "ack"); return d.ackErr }
func (d *fakeDelivery) Retry() error  { d.actions = append(d.actions, "retry"); return nil }
func (d *fakeDelivery) Reject() error { d.actions = append(d.actions, "reject"); return nil }
func (d *fakeDelivery) action() string {
	return strings.Join(d.actions, ",")
}

type fakeSender struct {
	err  error
	sent []Message
}

func (s *fakeSender) Send(_ context.Context, m Message) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, m)
	return nil
}

type handlerEnv struct {
	sender *fakeSender
	logs   *bytes.Buffer
	reg    *prometheus.Registry
	waits  []time.Duration
	h      *Handler
}

func newHandlerEnv(t *testing.T) *handlerEnv {
	t.Helper()
	e := &handlerEnv{sender: &fakeSender{}, logs: &bytes.Buffer{}, reg: prometheus.NewRegistry()}
	h, err := NewHandler(e.sender, slog.New(slog.NewJSONHandler(e.logs, nil)), observability.NewNotifierMetrics(e.reg))
	if err != nil {
		t.Fatal(err)
	}
	h.backoff = func(attempt int) time.Duration {
		e.waits = append(e.waits, Backoff(attempt))
		return time.Millisecond
	}
	e.h = h
	return e
}

func event(t *testing.T, email string, attempt int) (*fakeDelivery, queue.FailedMessage) {
	t.Helper()
	ev := queue.FailedMessage{
		VideoID: uuid.New(), UserEmail: email, OriginalName: "Férias.mp4",
		Error: "Não foi possível processar o vídeo.", FailedAt: time.Now(),
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeDelivery{body: b, attempt: attempt}, ev
}

func TestNewHandlerValidation(t *testing.T) {
	if _, err := NewHandler(nil, slog.Default(), observability.NewNotifierMetrics(prometheus.NewRegistry())); err == nil {
		t.Error("sender nulo deveria falhar")
	}
}

func TestHandleSuccess(t *testing.T) {
	e := newHandlerEnv(t)
	d, ev := event(t, "maria@example.com", 1)

	e.h.Handle(context.Background(), d)

	if d.action() != "ack" || len(e.sender.sent) != 1 {
		t.Fatalf("ação = %q, enviados = %d", d.action(), len(e.sender.sent))
	}
	if m := e.sender.sent[0]; m.To != "maria@example.com" || !strings.Contains(m.Subject, "Férias.mp4") {
		t.Errorf("mensagem = %+v", m)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, `"msg":"e-mail de falha enviado"`) || !strings.Contains(logs, ev.VideoID.String()) {
		t.Errorf("log deveria registrar o envio com video_id:\n%s", logs)
	}
	for _, leak := range []string{"maria@example.com", "Olá", "Motivo"} {
		if strings.Contains(logs, leak) {
			t.Errorf("log não deveria conter %q:\n%s", leak, logs)
		}
	}
}

func TestHandleInvalidMessage(t *testing.T) {
	for _, body := range []string{"lixo", `{}`, `{"video_id":"` + uuid.NewString() + `"}`} {
		e := newHandlerEnv(t)
		d := &fakeDelivery{body: []byte(body), attempt: 1}
		e.h.Handle(context.Background(), d)
		if d.action() != "reject" || len(e.sender.sent) != 0 {
			t.Errorf("%q: ação = %q", body, d.action())
		}
	}
}

func TestHandleInvalidEmail(t *testing.T) {
	for _, email := range []string{"nao-e-email", "maria@example.com\r\nBcc: x@evil.com"} {
		e := newHandlerEnv(t)
		d, _ := event(t, email, 1)
		e.h.Handle(context.Background(), d)
		if d.action() != "reject" || len(e.sender.sent) != 0 {
			t.Errorf("%q: ação = %q", email, d.action())
		}
	}
}

func TestHandleSenderRejectsRecipient(t *testing.T) {
	e := newHandlerEnv(t)
	e.sender.err = ErrInvalidRecipient
	d, _ := event(t, "maria@example.com", 1)
	e.h.Handle(context.Background(), d)
	if d.action() != "reject" || len(e.waits) != 0 {
		t.Errorf("ação = %q, backoffs = %v", d.action(), e.waits)
	}
}

func TestHandleSMTPFailureRetriesWithBackoff(t *testing.T) {
	for attempt := 1; attempt <= 3; attempt++ {
		e := newHandlerEnv(t)
		e.sender.err = errors.New("smtp: conectar em mailpit:1025: connection refused")
		d, _ := event(t, "maria@example.com", attempt)

		e.h.Handle(context.Background(), d)

		if d.action() != "retry" {
			t.Errorf("tentativa %d: ação = %q, esperado retry", attempt, d.action())
		}
		if len(e.waits) != 1 || e.waits[0] != time.Duration(attempt)*2*time.Second {
			t.Errorf("tentativa %d: backoff = %v, esperado %s", attempt, e.waits, time.Duration(attempt)*2*time.Second)
		}
		if !strings.Contains(e.logs.String(), "connection refused") {
			t.Error("o erro do SMTP deveria ir para o log")
		}
	}
}

func TestHandleShutdownDuringBackoff(t *testing.T) {
	e := newHandlerEnv(t)
	e.sender.err = errors.New("smtp fora")
	e.h.backoff = func(int) time.Duration { return time.Hour }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d, _ := event(t, "maria@example.com", 1)

	done := make(chan struct{})
	go func() { e.h.Handle(ctx, d); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("o backoff deveria respeitar o contexto")
	}
	if len(d.actions) != 0 {
		t.Errorf("nenhuma ação esperada (o evento volta sozinho para a fila), obtido %v", d.actions)
	}
}

func TestHandleAckErrorIsLogged(t *testing.T) {
	e := newHandlerEnv(t)
	d, _ := event(t, "maria@example.com", 1)
	d.ackErr = errors.New("canal fechado")
	e.h.Handle(context.Background(), d)
	if !strings.Contains(e.logs.String(), "canal fechado") {
		t.Error("falha no ack deveria ir para o log")
	}
}

func TestBackoff(t *testing.T) {
	for attempt, want := range map[int]time.Duration{0: 2 * time.Second, 1: 2 * time.Second, 2: 4 * time.Second, 5: 10 * time.Second} {
		if got := Backoff(attempt); got != want {
			t.Errorf("Backoff(%d) = %s, esperado %s", attempt, got, want)
		}
	}
}

func TestEmailMetrics(t *testing.T) {
	emails := func(t *testing.T, e *handlerEnv, result string) float64 {
		t.Helper()
		return obstest.Value(t, e.reg, "fiapx_notifier_emails_total", map[string]string{"result": result})
	}
	tests := []struct {
		name  string
		email string
		body  string
		err   error
		want  string
	}{
		{"enviado", "maria@example.com", "", nil, observability.EmailSent},
		{"falha no SMTP", "maria@example.com", "", errors.New("smtp fora"), observability.EmailRetry},
		{"evento inválido", "", "lixo", nil, observability.EmailInvalid},
		{"e-mail inválido", "nao-e-email", "", nil, observability.EmailInvalid},
		{"servidor recusa o destinatário", "maria@example.com", "", ErrInvalidRecipient, observability.EmailInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newHandlerEnv(t)
			e.sender.err = tt.err
			d, _ := event(t, tt.email, 1)
			if tt.body != "" {
				d.body = []byte(tt.body)
			}
			e.h.Handle(context.Background(), d)
			if got := emails(t, e, tt.want); got != 1 {
				t.Errorf("emails{result=%q} = %v, esperado 1", tt.want, got)
			}
			if total := obstest.Value(t, e.reg, "fiapx_notifier_emails_total", nil); total != 1 {
				t.Errorf("total contado = %v, esperado 1", total)
			}
		})
	}
}

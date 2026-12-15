package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/processor"
	"github.com/AuroNet0/fiapx/internal/queue"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/video"
)

// --- fakes -----------------------------------------------------------------

type fakeDelivery struct {
	body    []byte
	attempt int
	actions []string
	ackErr  error
}

func (d *fakeDelivery) Body() []byte { return d.body }
func (d *fakeDelivery) Attempt() int { return d.attempt }
func (d *fakeDelivery) Ack() error   { d.actions = append(d.actions, "ack"); return d.ackErr }
func (d *fakeDelivery) Retry() error { d.actions = append(d.actions, "retry"); return nil }
func (d *fakeDelivery) Reject() error {
	d.actions = append(d.actions, "reject")
	return nil
}

func (d *fakeDelivery) action() string { return strings.Join(d.actions, ",") }

type fakeStore struct {
	videos        map[uuid.UUID]video.Video
	emails        map[uuid.UUID]string
	processingErr error
	completedErr  error
	failedErr     error
	getErr        error
	completed     map[uuid.UUID][2]any // frames, zip
	failedMsg     map[uuid.UUID]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		videos: map[uuid.UUID]video.Video{}, emails: map[uuid.UUID]string{},
		completed: map[uuid.UUID][2]any{}, failedMsg: map[uuid.UUID]string{},
	}
}

func (s *fakeStore) add(status video.Status) video.Video {
	v := video.Video{ID: uuid.New(), UserID: uuid.New(), OriginalName: "Férias.MP4", Status: status}
	s.videos[v.ID] = v
	s.emails[v.ID] = "maria@example.com"
	return v
}

func (s *fakeStore) MarkProcessing(_ context.Context, id uuid.UUID) (video.Video, error) {
	if s.processingErr != nil {
		return video.Video{}, s.processingErr
	}
	v, ok := s.videos[id]
	if !ok {
		return video.Video{}, video.ErrNotFound
	}
	if v.Status == video.StatusCompleted || v.Status == video.StatusFailed {
		return v, video.ErrAlreadyFinished
	}
	v.Status = video.StatusProcessing
	v.Attempts++
	s.videos[id] = v
	return v, nil
}

func (s *fakeStore) MarkCompleted(_ context.Context, id uuid.UUID, frames int, zip string) error {
	if s.completedErr != nil {
		return s.completedErr
	}
	v := s.videos[id]
	v.Status = video.StatusCompleted
	s.videos[id] = v
	s.completed[id] = [2]any{frames, zip}
	return nil
}

func (s *fakeStore) MarkFailed(_ context.Context, id uuid.UUID, msg string) error {
	if s.failedErr != nil {
		return s.failedErr
	}
	v := s.videos[id]
	v.Status = video.StatusFailed
	s.videos[id] = v
	s.failedMsg[id] = msg
	return nil
}

func (s *fakeStore) GetWithOwnerEmail(_ context.Context, id uuid.UUID) (video.Video, string, error) {
	if s.getErr != nil {
		return video.Video{}, "", s.getErr
	}
	return s.videos[id], s.emails[id], nil
}

type fakeProc struct {
	result    processor.Result
	err       error
	calls     int
	gotVideo  string
	gotZip    string
	cancelCtx context.CancelFunc // simula SIGTERM + timeout durante o job
	during    func()             // executado no meio do processamento
}

func (p *fakeProc) Process(_ context.Context, _ uuid.UUID, videoPath, zipPath string) (processor.Result, error) {
	p.calls++
	p.gotVideo, p.gotZip = videoPath, zipPath
	if p.during != nil {
		p.during()
	}
	if p.cancelCtx != nil {
		p.cancelCtx()
	}
	if p.err != nil {
		return processor.Result{}, p.err
	}
	return p.result, nil
}

type fakeFiles struct {
	removed    []string
	removeErr  error
	resolveErr error
}

func (f *fakeFiles) Resolve(rel string) (string, error) {
	if f.resolveErr != nil {
		return "", f.resolveErr
	}
	return "/data/" + rel, nil
}

func (f *fakeFiles) Remove(rel string) error {
	f.removed = append(f.removed, rel)
	return f.removeErr
}

type fakeEvents struct {
	err    error
	events []queue.FailedMessage
}

func (e *fakeEvents) PublishFailed(_ context.Context, m queue.FailedMessage) error {
	if e.err != nil {
		return e.err
	}
	e.events = append(e.events, m)
	return nil
}

type env struct {
	store  *fakeStore
	proc   *fakeProc
	files  *fakeFiles
	events *fakeEvents
	logs   *bytes.Buffer
	reg    *prometheus.Registry
	ctx    context.Context
	h      *Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{store: newFakeStore(), proc: &fakeProc{result: processor.Result{FrameCount: 5}}, files: &fakeFiles{}, events: &fakeEvents{}, logs: &bytes.Buffer{}, reg: prometheus.NewRegistry()}
	h, err := NewHandler(e.store, e.proc, e.files, e.events, slog.New(slog.NewJSONHandler(e.logs, nil)), observability.NewWorkerMetrics(e.reg), 3)
	if err != nil {
		t.Fatal(err)
	}
	h.now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
	e.h = h
	return e
}

func job(t *testing.T, id uuid.UUID, attempt int) *fakeDelivery {
	t.Helper()
	b, err := json.Marshal(queue.ProcessMessage{VideoID: id})
	if err != nil {
		t.Fatal(err)
	}
	return &fakeDelivery{body: b, attempt: attempt}
}

// --- testes ----------------------------------------------------------------

func TestNewHandlerValidation(t *testing.T) {
	if _, err := NewHandler(nil, nil, nil, nil, nil, nil, 3); err == nil {
		t.Error("dependências nulas deveriam falhar")
	}
	if _, err := NewHandler(newFakeStore(), &fakeProc{}, &fakeFiles{}, &fakeEvents{}, slog.Default(), observability.NewWorkerMetrics(prometheus.NewRegistry()), 0); err == nil {
		t.Error("maxAttempts zero deveria falhar")
	}
}

func TestSuccess(t *testing.T) {
	e := newEnv(t)
	v := e.store.add(video.StatusPending)
	d := job(t, v.ID, 1)

	e.h.Handle(context.Background(), d)

	if d.action() != "ack" {
		t.Fatalf("ação = %q, esperado ack", d.action())
	}
	zipRel := storage.OutputPath(v.ID)
	if got := e.store.completed[v.ID]; got != [2]any{5, zipRel} {
		t.Errorf("MarkCompleted = %v, esperado [5 %s]", got, zipRel)
	}
	if e.proc.gotVideo != "/data/"+v.UploadPath() || e.proc.gotZip != "/data/"+zipRel {
		t.Errorf("processor recebeu %q -> %q", e.proc.gotVideo, e.proc.gotZip)
	}
	if len(e.files.removed) != 1 || e.files.removed[0] != v.UploadPath() {
		t.Errorf("upload removido = %v", e.files.removed)
	}
	if len(e.events.events) != 0 {
		t.Error("nenhum evento de falha esperado")
	}
	for _, want := range []string{`"msg":"job concluído"`, `"frames":5`, `"duration_ms"`, `"attempt":1`, `"video_id":"` + v.ID.String()} {
		if !strings.Contains(e.logs.String(), want) {
			t.Errorf("log deveria conter %s:\n%s", want, e.logs)
		}
	}
}

func TestIdempotentAlreadyFinished(t *testing.T) {
	for _, status := range []video.Status{video.StatusCompleted, video.StatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			e := newEnv(t)
			v := e.store.add(status)
			d := job(t, v.ID, 1) // mensagem duplicada: nova entrega, não retry

			e.h.Handle(context.Background(), d)

			if d.action() != "ack" || e.proc.calls != 0 || len(e.files.removed) != 0 {
				t.Errorf("ação = %q, processamentos = %d, remoções = %v", d.action(), e.proc.calls, e.files.removed)
			}
			if len(e.events.events) != 0 || e.store.videos[v.ID].Status != status {
				t.Errorf("não deveria gerar evento (2º e-mail) nem mudar o status: eventos = %d, status = %s",
					len(e.events.events), e.store.videos[v.ID].Status)
			}
		})
	}
}

// Uma nova tentativa transitória encontra o vídeo em PROCESSANDO e segue.
func TestRetryOfProcessingVideoContinues(t *testing.T) {
	e := newEnv(t)
	v := e.store.add(video.StatusProcessing)
	d := job(t, v.ID, 2)
	e.h.Handle(context.Background(), d)
	if d.action() != "ack" || e.proc.calls != 1 || e.store.videos[v.ID].Status != video.StatusCompleted {
		t.Errorf("ação = %q, processamentos = %d, status = %s", d.action(), e.proc.calls, e.store.videos[v.ID].Status)
	}
}

func TestVideoNotFound(t *testing.T) {
	e := newEnv(t)
	d := job(t, uuid.New(), 1)
	e.h.Handle(context.Background(), d)
	if d.action() != "ack" || e.proc.calls != 0 {
		t.Errorf("ação = %q, processamentos = %d", d.action(), e.proc.calls)
	}
}

func TestInvalidMessage(t *testing.T) {
	for _, body := range []string{"lixo", `{}`, `{"video_id":"x"}`} {
		e := newEnv(t)
		d := &fakeDelivery{body: []byte(body), attempt: 1}
		e.h.Handle(context.Background(), d)
		if d.action() != "reject" || e.proc.calls != 0 {
			t.Errorf("%q: ação = %q, esperado reject", body, d.action())
		}
	}
}

func TestPermanentErrors(t *testing.T) {
	for _, procErr := range []error{
		fmt.Errorf("%w: exit status 1: moov atom not found", processor.ErrExtraction),
		processor.ErrNoFrames,
	} {
		t.Run(procErr.Error(), func(t *testing.T) {
			e := newEnv(t)
			e.proc.err = procErr
			v := e.store.add(video.StatusPending)
			d := job(t, v.ID, 1) // primeira tentativa: mesmo assim não repete

			e.h.Handle(context.Background(), d)

			if d.action() != "ack" {
				t.Fatalf("ação = %q, esperado ack (sem nova tentativa)", d.action())
			}
			if e.store.failedMsg[v.ID] != MsgInvalidVideo {
				t.Errorf("mensagem no banco = %q", e.store.failedMsg[v.ID])
			}
			if len(e.events.events) != 1 {
				t.Fatalf("eventos = %d, esperado 1", len(e.events.events))
			}
			ev := e.events.events[0]
			if ev.VideoID != v.ID || ev.UserEmail != "maria@example.com" || ev.OriginalName != "Férias.MP4" ||
				ev.Error != MsgInvalidVideo || ev.FailedAt.IsZero() {
				t.Errorf("evento = %+v", ev)
			}
			if len(e.files.removed) != 1 || e.files.removed[0] != v.UploadPath() {
				t.Errorf("upload removido = %v", e.files.removed)
			}
			// Detalhe técnico só no log.
			if strings.Contains(ev.Error, "moov") || strings.Contains(e.store.failedMsg[v.ID], "moov") {
				t.Error("detalhe técnico vazou para o banco/evento")
			}
			if !errors.Is(procErr, processor.ErrNoFrames) && !strings.Contains(e.logs.String(), "moov atom not found") {
				t.Error("detalhe técnico deveria estar no log")
			}
		})
	}
}

func TestTransientErrorWithAttemptsLeft(t *testing.T) {
	for attempt := 1; attempt <= 2; attempt++ {
		e := newEnv(t)
		e.proc.err = fmt.Errorf("%w após 10m", processor.ErrTimeout)
		v := e.store.add(video.StatusPending)
		d := job(t, v.ID, attempt)

		e.h.Handle(context.Background(), d)

		if d.action() != "retry" {
			t.Errorf("tentativa %d: ação = %q, esperado retry", attempt, d.action())
		}
		if _, failed := e.store.failedMsg[v.ID]; failed || len(e.events.events) != 0 || len(e.files.removed) != 0 {
			t.Errorf("tentativa %d: não deveria marcar ERRO, notificar nem apagar o upload", attempt)
		}
	}
}

func TestTransientErrorOnLastAttempt(t *testing.T) {
	e := newEnv(t)
	e.proc.err = fmt.Errorf("%w após 1ms", processor.ErrTimeout)
	v := e.store.add(video.StatusPending)
	d := job(t, v.ID, 3)

	e.h.Handle(context.Background(), d)

	if d.action() != "reject" {
		t.Fatalf("ação = %q, esperado reject (DLQ)", d.action())
	}
	if e.store.failedMsg[v.ID] != MsgTemporaryFailure {
		t.Errorf("mensagem = %q", e.store.failedMsg[v.ID])
	}
	if len(e.events.events) != 1 || e.events.events[0].Error != MsgTemporaryFailure {
		t.Errorf("eventos = %+v", e.events.events)
	}
	if len(e.files.removed) != 1 {
		t.Errorf("upload deveria ser apagado: %v", e.files.removed)
	}
}

func TestTransientInfrastructureErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env)
	}{
		{"banco ao marcar PROCESSANDO", func(e *env) { e.store.processingErr = errors.New("banco fora") }},
		{"banco ao marcar CONCLUIDO", func(e *env) { e.store.completedErr = errors.New("banco fora") }},
		{"storage ao resolver caminho", func(e *env) { e.files.resolveErr = errors.New("caminho inválido") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			tt.setup(e)
			v := e.store.add(video.StatusPending)
			d := job(t, v.ID, 1)
			e.h.Handle(context.Background(), d)
			if d.action() != "retry" {
				t.Errorf("ação = %q, esperado retry", d.action())
			}
		})
	}
}

func TestFailureNotificationErrorsRetry(t *testing.T) {
	tests := []struct {
		name    string
		attempt int
		procErr error
		setup   func(e *env)
	}{
		{"publicação falha (erro permanente)", 1, processor.ErrNoFrames, func(e *env) { e.events.err = errors.New("broker fora") }},
		{"publicação falha (última tentativa)", 3, processor.ErrTimeout, func(e *env) { e.events.err = errors.New("broker fora") }},
		{"MarkFailed falha", 1, processor.ErrNoFrames, func(e *env) { e.store.failedErr = errors.New("banco fora") }},
		{"busca do dono falha", 1, processor.ErrNoFrames, func(e *env) { e.store.getErr = errors.New("banco fora") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.proc.err = tt.procErr
			tt.setup(e)
			v := e.store.add(video.StatusPending)
			d := job(t, v.ID, tt.attempt)

			e.h.Handle(context.Background(), d)

			if d.action() != "retry" {
				t.Errorf("ação = %q, esperado retry (não perder a notificação)", d.action())
			}
			if len(e.files.removed) != 0 {
				t.Error("o upload não deveria ser apagado antes da notificação")
			}
			// Sem ERRO gravado, a nova entrega não é tratada como duplicada.
			if tt.name != "MarkFailed falha" && e.store.videos[v.ID].Status == video.StatusFailed {
				t.Error("o vídeo não deveria ficar em ERRO se o evento não foi publicado")
			}
		})
	}
}

func TestShutdownDuringJobLeavesMessageUnacked(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	e.proc.cancelCtx = cancel
	e.proc.err = fmt.Errorf("extração cancelada: %w", context.Canceled)
	v := e.store.add(video.StatusPending)
	d := job(t, v.ID, 1)

	e.h.Handle(ctx, d)

	if len(d.actions) != 0 {
		t.Errorf("nenhuma ação esperada (a mensagem volta sozinha para a fila), obtido %v", d.actions)
	}
	if _, failed := e.store.failedMsg[v.ID]; failed {
		t.Error("não deveria marcar ERRO no desligamento")
	}
}

func TestRemoveUploadErrorDoesNotFailJob(t *testing.T) {
	e := newEnv(t)
	e.files.removeErr = errors.New("permissão negada")
	v := e.store.add(video.StatusPending)
	d := job(t, v.ID, 1)
	e.h.Handle(context.Background(), d)
	if d.action() != "ack" || !strings.Contains(e.logs.String(), "permissão negada") {
		t.Errorf("ação = %q; o erro de remoção deveria só ir para o log", d.action())
	}
}

func TestAckErrorIsLogged(t *testing.T) {
	e := newEnv(t)
	v := e.store.add(video.StatusPending)
	d := job(t, v.ID, 1)
	d.ackErr = errors.New("canal fechado")
	e.h.Handle(context.Background(), d)
	if !strings.Contains(e.logs.String(), "canal fechado") {
		t.Error("falha no ack deveria ser registrada no log")
	}
}

func TestIsPermanent(t *testing.T) {
	if !IsPermanent(fmt.Errorf("x: %w", processor.ErrExtraction)) || !IsPermanent(processor.ErrNoFrames) {
		t.Error("erros do vídeo deveriam ser permanentes")
	}
	if IsPermanent(processor.ErrTimeout) || IsPermanent(errors.New("banco fora")) || IsPermanent(context.Canceled) {
		t.Error("timeout/infra não são permanentes")
	}
}

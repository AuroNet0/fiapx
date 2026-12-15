package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/observability/obstest"
	"github.com/AuroNet0/fiapx/internal/processor"
	"github.com/AuroNet0/fiapx/internal/video"
)

func jobs(t *testing.T, e *env, result string) float64 {
	t.Helper()
	return obstest.Value(t, e.reg, "fiapx_worker_jobs_total", map[string]string{"result": result})
}

func TestJobMetricsByResult(t *testing.T) {
	tests := []struct {
		name    string
		status  video.Status
		attempt int
		body    string // se preenchido, substitui a mensagem
		missing bool   // job de vídeo inexistente
		setup   func(e *env)
		want    string
	}{
		{name: "sucesso", status: video.StatusPending, attempt: 1, want: observability.JobSuccess},
		{name: "duplicado", status: video.StatusCompleted, attempt: 1, want: observability.JobDuplicate},
		{name: "inexistente", missing: true, attempt: 1, want: observability.JobNotFound},
		{name: "mensagem inválida", body: "lixo", attempt: 1, want: observability.JobRejected},
		{name: "vídeo inválido", status: video.StatusPending, attempt: 1, want: observability.JobInvalidVideo,
			setup: func(e *env) { e.proc.err = processor.ErrNoFrames }},
		{name: "transitório com tentativas", status: video.StatusPending, attempt: 1, want: observability.JobRetry,
			setup: func(e *env) { e.proc.err = processor.ErrTimeout }},
		{name: "transitório na última", status: video.StatusPending, attempt: 3, want: observability.JobFailed,
			setup: func(e *env) { e.proc.err = processor.ErrTimeout }},
		{name: "falha ao publicar video.failed", status: video.StatusPending, attempt: 1, want: observability.JobRetry,
			setup: func(e *env) { e.proc.err = processor.ErrNoFrames; e.events.err = errors.New("broker fora") }},
		{name: "interrompido no desligamento", status: video.StatusPending, attempt: 1, want: observability.JobInterrupted,
			setup: func(e *env) {
				ctx, cancel := context.WithCancel(context.Background())
				e.proc.cancelCtx = cancel
				e.proc.err = fmt.Errorf("cancelado: %w", context.Canceled)
				e.ctx = ctx
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.ctx = context.Background()
			if tt.setup != nil {
				tt.setup(e)
			}
			id := uuid.New()
			if !tt.missing && tt.body == "" {
				id = e.store.add(tt.status).ID
			}
			d := job(t, id, tt.attempt)
			if tt.body != "" {
				d.body = []byte(tt.body)
			}

			e.h.Handle(e.ctx, d)

			if got := jobs(t, e, tt.want); got != 1 {
				t.Errorf("jobs{result=%q} = %v, esperado 1", tt.want, got)
			}
			if total := obstest.Value(t, e.reg, "fiapx_worker_jobs_total", nil); total != 1 {
				t.Errorf("total de jobs contados = %v, esperado 1", total)
			}
			if g := obstest.Value(t, e.reg, "fiapx_worker_jobs_in_progress", nil); g != 0 {
				t.Errorf("jobs em andamento após o fim = %v", g)
			}
		})
	}
}

func TestProcessingMetrics(t *testing.T) {
	e := newEnv(t)
	v := e.store.add(video.StatusPending)
	e.proc.result = processor.Result{FrameCount: 12}
	var during float64
	e.proc.during = func() { during = obstest.Value(t, e.reg, "fiapx_worker_jobs_in_progress", nil) }

	e.h.Handle(context.Background(), job(t, v.ID, 1))

	if during != 1 {
		t.Errorf("jobs em andamento durante o processamento = %v, esperado 1", during)
	}
	if n := obstest.Value(t, e.reg, "fiapx_worker_job_duration_seconds", map[string]string{"outcome": "success"}); n != 1 {
		t.Errorf("observações de duração (success) = %v", n)
	}
	if n := obstest.Value(t, e.reg, "fiapx_worker_frames_per_video", nil); n != 1 {
		t.Errorf("observações de frames = %v", n)
	}

	// Falha: duração registrada como failure, sem frames.
	e2 := newEnv(t)
	e2.proc.err = processor.ErrNoFrames
	e2.h.Handle(context.Background(), job(t, e2.store.add(video.StatusPending).ID, 1))
	if n := obstest.Value(t, e2.reg, "fiapx_worker_job_duration_seconds", map[string]string{"outcome": "failure"}); n != 1 {
		t.Errorf("observações de duração (failure) = %v", n)
	}
	if n := obstest.Value(t, e2.reg, "fiapx_worker_frames_per_video", nil); n != 0 {
		t.Errorf("frames não deveriam ser registrados na falha: %v", n)
	}
}

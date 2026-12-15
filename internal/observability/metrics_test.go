package observability

import (
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/AuroNet0/fiapx/internal/observability/obstest"
)

func TestNewRegistryIncludesProcessAndRuntimeMetrics(t *testing.T) {
	reg := NewRegistry()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	for _, want := range []string{"go_goroutines", "go_memstats_alloc_bytes", "process_cpu_seconds_total"} {
		if !names[want] {
			t.Errorf("métrica padrão %s ausente", want)
		}
	}
}

func TestMetricsAreZeroInitialized(t *testing.T) {
	reg := prometheus.NewRegistry()
	NewAPIMetrics(reg)
	NewWorkerMetrics(reg)
	NewNotifierMetrics(reg)
	for name, n := range map[string]int{
		"fiapx_api_uploads_total":       5,
		"fiapx_worker_jobs_total":       8,
		"fiapx_notifier_emails_total":   3,
		"fiapx_worker_jobs_in_progress": 1,
	} {
		got, err := testutil.GatherAndCount(reg, name)
		if err != nil {
			t.Fatal(err)
		}
		if got != n {
			t.Errorf("%s: %d séries iniciais, esperado %d", name, got, n)
		}
	}
}

func TestMetricNamesHavePrefix(t *testing.T) {
	reg := prometheus.NewRegistry()
	api := NewAPIMetrics(reg)
	api.ObserveRequest("GET", "/x", 200, time.Millisecond)
	w := NewWorkerMetrics(reg)
	w.Processed(true, time.Second)
	w.Frames(3)
	NewNotifierMetrics(reg)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if !strings.HasPrefix(mf.GetName(), "fiapx_") {
			t.Errorf("métrica sem prefixo fiapx_: %s", mf.GetName())
		}
	}
}

func TestMetricHelpers(t *testing.T) {
	reg := prometheus.NewRegistry()
	api := NewAPIMetrics(reg)
	api.ObserveRequest("POST", "/videos", 202, 50*time.Millisecond)
	api.ObserveRequest("POST", "/videos", 503, time.Millisecond)
	api.Upload(UploadAccepted)
	w := NewWorkerMetrics(reg)
	done := w.JobStarted()
	if v := obstest.Value(t, reg, "fiapx_worker_jobs_in_progress", nil); v != 1 {
		t.Errorf("em andamento = %v", v)
	}
	done()
	w.Job(JobSuccess)
	w.Processed(false, time.Second)
	n := NewNotifierMetrics(reg)
	n.Email(EmailSent)

	for _, c := range []struct {
		name   string
		labels map[string]string
		want   float64
	}{
		{"fiapx_http_requests_total", map[string]string{"route": "/videos", "status": "202"}, 1},
		{"fiapx_http_requests_total", map[string]string{"status": "503"}, 1},
		{"fiapx_http_request_duration_seconds", map[string]string{"route": "/videos"}, 2},
		{"fiapx_api_uploads_total", map[string]string{"result": UploadAccepted}, 1},
		{"fiapx_worker_jobs_in_progress", nil, 0},
		{"fiapx_worker_jobs_total", map[string]string{"result": JobSuccess}, 1},
		{"fiapx_worker_job_duration_seconds", map[string]string{"outcome": "failure"}, 1},
		{"fiapx_notifier_emails_total", map[string]string{"result": EmailSent}, 1},
	} {
		if got := obstest.Value(t, reg, c.name, c.labels); got != c.want {
			t.Errorf("%s%v = %v, esperado %v", c.name, c.labels, got, c.want)
		}
	}
}

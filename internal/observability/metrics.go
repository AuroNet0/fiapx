package observability

import (
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Todas as métricas da aplicação começam com este prefixo.
const namespace = "fiapx"

// NewRegistry cria um registry próprio (não o global) já com as métricas
// padrão de processo e do runtime Go.
func NewRegistry() *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		collectors.NewGoCollector(),
	)
	return reg
}

// Resultados de upload (fiapx_api_uploads_total{result}).
const (
	UploadAccepted         = "accepted"
	UploadInvalid          = "invalid"
	UploadTooLarge         = "too_large"
	UploadQueueUnavailable = "queue_unavailable"
	UploadError            = "error"
)

// APIMetrics são as métricas da api.
type APIMetrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	uploads  *prometheus.CounterVec
}

// NewAPIMetrics registra as métricas da api em reg.
func NewAPIMetrics(reg prometheus.Registerer) *APIMetrics {
	m := &APIMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: "http", Name: "requests_total",
			Help: "Requisições HTTP por método, rota (padrão registrado, ex. /videos/:id) e status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: "http", Name: "request_duration_seconds",
			Help:    "Duração das requisições HTTP por método e rota.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60},
		}, []string{"method", "route"}),
		uploads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: "api", Name: "uploads_total",
			Help: "Uploads de vídeo por resultado.",
		}, []string{"result"}),
	}
	reg.MustRegister(m.requests, m.duration, m.uploads)
	// Séries com zero desde o início: o dashboard mostra 0 em vez de "sem dados".
	for _, r := range []string{UploadAccepted, UploadInvalid, UploadTooLarge, UploadQueueUnavailable, UploadError} {
		m.uploads.WithLabelValues(r)
	}
	return m
}

// ObserveRequest registra uma requisição. route deve ser o padrão da rota,
// nunca o path real, para não explodir a cardinalidade.
func (m *APIMetrics) ObserveRequest(method, route string, status int, d time.Duration) {
	m.requests.WithLabelValues(method, route, statusLabel(status)).Inc()
	m.duration.WithLabelValues(method, route).Observe(d.Seconds())
}

// Upload conta um upload pelo resultado.
func (m *APIMetrics) Upload(result string) {
	m.uploads.WithLabelValues(result).Inc()
}

func statusLabel(status int) string {
	return strconv.Itoa(status)
}

// Resultados de job do worker (fiapx_worker_jobs_total{result}).
const (
	JobSuccess      = "success"
	JobDuplicate    = "duplicate"
	JobNotFound     = "not_found"
	JobInvalidVideo = "invalid_video"
	JobRetry        = "retry"
	JobFailed       = "failed"
	JobRejected     = "rejected"
	JobInterrupted  = "interrupted"
)

// WorkerMetrics são as métricas do worker.
type WorkerMetrics struct {
	jobs       *prometheus.CounterVec
	duration   *prometheus.HistogramVec
	inProgress prometheus.Gauge
	frames     prometheus.Histogram
}

// NewWorkerMetrics registra as métricas do worker em reg.
func NewWorkerMetrics(reg prometheus.Registerer) *WorkerMetrics {
	m := &WorkerMetrics{
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: "worker", Name: "jobs_total",
			Help: "Jobs de processamento por resultado.",
		}, []string{"result"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: "worker", Name: "job_duration_seconds",
			Help:    "Duração do processamento de um vídeo (ffmpeg + ZIP + banco), por desfecho.",
			Buckets: []float64{.1, .25, .5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600},
		}, []string{"outcome"}),
		inProgress: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace, Subsystem: "worker", Name: "jobs_in_progress",
			Help: "Jobs sendo processados agora nesta instância.",
		}),
		frames: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace, Subsystem: "worker", Name: "frames_per_video",
			Help:    "Frames extraídos por vídeo concluído.",
			Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600},
		}),
	}
	reg.MustRegister(m.jobs, m.duration, m.inProgress, m.frames)
	for _, r := range []string{JobSuccess, JobDuplicate, JobNotFound, JobInvalidVideo, JobRetry, JobFailed, JobRejected, JobInterrupted} {
		m.jobs.WithLabelValues(r)
	}
	return m
}

// JobStarted marca um job em andamento; chame a função devolvida ao terminar.
func (m *WorkerMetrics) JobStarted() (done func()) {
	m.inProgress.Inc()
	return m.inProgress.Dec
}

// Job conta um job pelo resultado.
func (m *WorkerMetrics) Job(result string) {
	m.jobs.WithLabelValues(result).Inc()
}

// Processed registra a duração de um vídeo processado (success ou failure).
func (m *WorkerMetrics) Processed(success bool, d time.Duration) {
	outcome := "failure"
	if success {
		outcome = "success"
	}
	m.duration.WithLabelValues(outcome).Observe(d.Seconds())
}

// Frames registra quantos frames um vídeo concluído gerou.
func (m *WorkerMetrics) Frames(n int) {
	m.frames.Observe(float64(n))
}

// Resultados de e-mail do notifier (fiapx_notifier_emails_total{result}).
const (
	EmailSent    = "sent"
	EmailRetry   = "retry"
	EmailInvalid = "invalid"
)

// NotifierMetrics são as métricas do notifier.
type NotifierMetrics struct {
	emails *prometheus.CounterVec
}

// NewNotifierMetrics registra as métricas do notifier em reg.
func NewNotifierMetrics(reg prometheus.Registerer) *NotifierMetrics {
	m := &NotifierMetrics{
		emails: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Subsystem: "notifier", Name: "emails_total",
			Help: "E-mails de falha por resultado.",
		}, []string{"result"}),
	}
	reg.MustRegister(m.emails)
	for _, r := range []string{EmailSent, EmailRetry, EmailInvalid} {
		m.emails.WithLabelValues(r)
	}
	return m
}

// Email conta um e-mail pelo resultado.
func (m *NotifierMetrics) Email(result string) {
	m.emails.WithLabelValues(result).Inc()
}

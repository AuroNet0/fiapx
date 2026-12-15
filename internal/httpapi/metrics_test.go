package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/observability/obstest"
	"github.com/AuroNet0/fiapx/internal/video"
)

func counter(t *testing.T, env testEnv, name string, labels map[string]string) float64 {
	t.Helper()
	return obstest.Value(t, env.reg, name, labels)
}

func TestHTTPMetricsUseRoutePattern(t *testing.T) {
	fv := &fakeVideos{getErr: video.ErrNotFound}
	env := videoEnv(t, fv, 1<<20)
	for range 3 {
		env.do(http.MethodGet, "/videos/"+uuid.NewString(), "", bearer) // IDs diferentes, mesma rota
	}
	env.do(http.MethodGet, "/nao-existe/"+uuid.NewString(), "", nil)

	if got := counter(t, env, "fiapx_http_requests_total", map[string]string{"method": "GET", "route": "/videos/:id", "status": "404"}); got != 3 {
		t.Errorf("GET /videos/:id 404 = %v, esperado 3", got)
	}
	if got := counter(t, env, "fiapx_http_request_duration_seconds", map[string]string{"method": "GET", "route": "/videos/:id"}); got != 3 {
		t.Errorf("observações do histograma = %v, esperado 3", got)
	}
	if got := counter(t, env, "fiapx_http_requests_total", map[string]string{"route": "(sem rota)", "status": "404"}); got != 1 {
		t.Errorf("rota inexistente = %v, esperado 1", got)
	}

	// Nenhuma série com o path real (cardinalidade controlada).
	n, err := testutil.GatherAndCount(env.reg, "fiapx_http_requests_total")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("séries de fiapx_http_requests_total = %d, esperado 2", n)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	env := defaultEnv(t)
	env.do(http.MethodGet, "/healthz", "", nil)
	w := env.do(http.MethodGet, "/metrics", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `fiapx_http_requests_total{method="GET",route="/healthz",status="200"} 1`) {
		t.Errorf("/metrics deveria expor a requisição ao /healthz:\n%s", body)
	}
	if strings.Contains(body, `route="/metrics"`) {
		t.Error("/metrics não deveria contar a si mesmo")
	}
	if strings.Contains(env.logs.String(), `"route":"/metrics"`) || strings.Contains(env.logs.String(), `"route":"/healthz"`) {
		t.Errorf("/metrics e /healthz não deveriam ir para o log:\n%s", env.logs)
	}
}

func TestUploadMetrics(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"aceito", nil, observability.UploadAccepted},
		{"formato", video.ErrUnsupportedFormat, observability.UploadInvalid},
		{"conteúdo", video.ErrInvalidContent, observability.UploadInvalid},
		{"grande", video.ErrTooLarge, observability.UploadTooLarge},
		{"fila", fmt.Errorf("%w: x", video.ErrQueueUnavailable), observability.UploadQueueUnavailable},
		{"interno", errors.New("disco"), observability.UploadError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := videoEnv(t, &fakeVideos{uploadErr: tt.err, uploadID: uuid.New()}, 1<<20)
			env.upload(t, formPart{field: "video", filename: "v.mp4", content: []byte("x")})
			if got := counter(t, env, "fiapx_api_uploads_total", map[string]string{"result": tt.want}); got != 1 {
				t.Errorf("uploads{result=%q} = %v, esperado 1", tt.want, got)
			}
		})
	}

	t.Run("sem campo video e corpo grande demais", func(t *testing.T) {
		env := videoEnv(t, &fakeVideos{}, 10)
		env.upload(t, formPart{field: "outro", content: []byte("x")})
		env.upload(t, formPart{field: "video", filename: "v.mp4", content: make([]byte, 64<<10)})
		if got := counter(t, env, "fiapx_api_uploads_total", map[string]string{"result": observability.UploadInvalid}); got != 1 {
			t.Errorf("invalid = %v", got)
		}
		if got := counter(t, env, "fiapx_api_uploads_total", map[string]string{"result": observability.UploadTooLarge}); got != 1 {
			t.Errorf("too_large = %v", got)
		}
	})
}

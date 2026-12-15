package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// TestGrafanaDashboard valida o dashboard versionado em
// deploy/grafana/dashboards/fiapx.json: JSON válido, painéis exigidos e
// nenhuma consulta usando uma métrica fiapx_* que o código não exporta.
func TestGrafanaDashboard(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "deploy", "grafana", "dashboards", "fiapx.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dash struct {
		UID    string `json:"uid"`
		Title  string `json:"title"`
		Panels []struct {
			ID      int    `json:"id"`
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(data, &dash); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if dash.UID != "fiapx" || dash.Title != "FIAP X" {
		t.Errorf("uid/título = %q/%q", dash.UID, dash.Title)
	}

	// Métricas que o código realmente exporta.
	reg := prometheus.NewRegistry()
	NewAPIMetrics(reg).ObserveRequest("GET", "/", 200, 0)
	w := NewWorkerMetrics(reg)
	w.Processed(true, 0)
	w.Frames(1)
	NewNotifierMetrics(reg)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, mf := range mfs {
		known[mf.GetName()] = true
		if mf.GetType().String() == "HISTOGRAM" {
			known[mf.GetName()+"_bucket"] = true
		}
	}

	ids := map[int]bool{}
	var titles, exprs []string
	metricRe := regexp.MustCompile(`fiapx_[a-z_]+`)
	for _, p := range dash.Panels {
		if ids[p.ID] {
			t.Errorf("id de painel repetido: %d", p.ID)
		}
		ids[p.ID] = true
		titles = append(titles, p.Title)
		if len(p.Targets) == 0 {
			t.Errorf("painel %q sem consulta", p.Title)
		}
		for _, tg := range p.Targets {
			exprs = append(exprs, tg.Expr)
			for _, m := range metricRe.FindAllString(tg.Expr, -1) {
				if !known[m] {
					t.Errorf("painel %q usa métrica inexistente %s", p.Title, m)
				}
			}
		}
	}
	all := strings.Join(titles, " | ")
	for _, want := range []string{"Uploads aceitos por minuto", "Vídeos processados por minuto", "p50 / p95",
		"Jobs em andamento por instância", "Vídeos processados por instância", "Profundidade das filas", "E-mails", "5xx"} {
		if !strings.Contains(all, want) {
			t.Errorf("painel %q ausente; painéis: %s", want, all)
		}
	}
	queries := strings.Join(exprs, "\n")
	for _, q := range []string{`video\\.process|`, `video\\.process\\.dlq`, `video\\.failed|`, `video\\.failed\\.dlq`} {
		if !strings.Contains(queries, q) {
			t.Errorf("o painel de filas deveria incluir %s", q)
		}
	}
}

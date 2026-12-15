package obstest

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestValue(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "c_total", Help: "h"}, []string{"a", "b"})
	g := prometheus.NewGauge(prometheus.GaugeOpts{Name: "g", Help: "h"})
	h := prometheus.NewHistogram(prometheus.HistogramOpts{Name: "h", Help: "h"})
	reg.MustRegister(c, g, h)
	c.WithLabelValues("1", "x").Add(2)
	c.WithLabelValues("1", "y").Add(3)
	g.Set(4)
	h.Observe(1)
	h.Observe(2)

	for _, tt := range []struct {
		name   string
		labels map[string]string
		want   float64
	}{
		{"c_total", map[string]string{"a": "1", "b": "x"}, 2},
		{"c_total", map[string]string{"a": "1"}, 5},
		{"c_total", map[string]string{"a": "2"}, 0},
		{"g", nil, 4},
		{"h", nil, 2},
		{"inexistente", nil, 0},
	} {
		if got := Value(t, reg, tt.name, tt.labels); got != tt.want {
			t.Errorf("Value(%s, %v) = %v, esperado %v", tt.name, tt.labels, got, tt.want)
		}
	}
}

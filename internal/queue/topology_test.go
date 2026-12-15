package queue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroNet0/fiapx/internal/config"
)

// TestTopologyMatchesDefinitions garante que as constantes do código batem
// com a topologia declarada em deploy/rabbitmq/definitions.json.
func TestTopologyMatchesDefinitions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "deploy", "rabbitmq", "definitions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var defs struct {
		Exchanges []struct{ Name string } `json:"exchanges"`
		Queues    []struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"queues"`
		Bindings []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
			RoutingKey  string `json:"routing_key"`
		} `json:"bindings"`
	}
	if err := json.Unmarshal(data, &defs); err != nil {
		t.Fatal(err)
	}

	exchanges := map[string]bool{}
	for _, e := range defs.Exchanges {
		exchanges[e.Name] = true
	}
	for _, e := range []string{ExchangeVideo, ExchangeDLX} {
		if !exchanges[e] {
			t.Errorf("exchange %q não declarada", e)
		}
	}

	queues := map[string]map[string]any{}
	for _, q := range defs.Queues {
		queues[q.Name] = q.Arguments
	}
	for _, q := range []string{QueueProcess, QueueFailed, QueueProcessDLQ, QueueFailedDLQ} {
		if _, ok := queues[q]; !ok {
			t.Errorf("fila %q não declarada", q)
		}
	}
	// As duas filas de trabalho são quorum, com limite de entregas e DLX.
	for q, limit := range map[string]float64{QueueProcess: 2, QueueFailed: 4} {
		args := queues[q]
		if args["x-queue-type"] != "quorum" {
			t.Errorf("%s deveria ser quorum", q)
		}
		if args["x-delivery-limit"] != limit {
			t.Errorf("%s: x-delivery-limit = %v, esperado %v", q, args["x-delivery-limit"], limit)
		}
		if args["x-dead-letter-exchange"] != ExchangeDLX {
			t.Errorf("%s: x-dead-letter-exchange = %v, esperado %s", q, args["x-dead-letter-exchange"], ExchangeDLX)
		}
	}

	bound := map[[3]string]bool{}
	for _, b := range defs.Bindings {
		bound[[3]string{b.Source, b.Destination, b.RoutingKey}] = true
	}
	for _, want := range [][3]string{
		{ExchangeVideo, QueueProcess, RoutingKeyProcess},
		{ExchangeVideo, QueueFailed, RoutingKeyFailed},
		{ExchangeDLX, QueueProcessDLQ, RoutingKeyProcess},
		{ExchangeDLX, QueueFailedDLQ, RoutingKeyFailed},
	} {
		if !bound[want] {
			t.Errorf("binding %v não declarado", want)
		}
	}
}

// TestDeliveryLimitMatchesConfig garante que MAX_DELIVERY_ATTEMPTS (padrão) e o
// x-delivery-limit da fila video.process andam juntos: limit = tentativas - 1.
func TestDeliveryLimitMatchesConfig(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "deploy", "rabbitmq", "definitions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var defs struct {
		Queues []struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"queues"`
	}
	if err := json.Unmarshal(data, &defs); err != nil {
		t.Fatal(err)
	}
	for _, q := range defs.Queues {
		if q.Name != QueueProcess {
			continue
		}
		limit, ok := q.Arguments["x-delivery-limit"].(float64)
		if !ok {
			t.Fatalf("%s sem x-delivery-limit numérico", QueueProcess)
		}
		if int(limit)+1 != config.DefaultMaxDeliveryAttempts {
			t.Errorf("x-delivery-limit = %v, mas DefaultMaxDeliveryAttempts = %d (esperado limit = tentativas - 1)",
				limit, config.DefaultMaxDeliveryAttempts)
		}
		return
	}
	t.Fatalf("fila %s não encontrada", QueueProcess)
}

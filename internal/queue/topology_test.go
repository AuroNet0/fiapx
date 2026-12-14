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
	if !exchanges[ExchangeVideo] {
		t.Errorf("exchange %q não declarada", ExchangeVideo)
	}

	queues := map[string]map[string]any{}
	for _, q := range defs.Queues {
		queues[q.Name] = q.Arguments
	}
	for _, q := range []string{QueueProcess, QueueFailed, QueueProcessDLQ} {
		if _, ok := queues[q]; !ok {
			t.Errorf("fila %q não declarada", q)
		}
	}
	if queues[QueueProcess]["x-queue-type"] != "quorum" {
		t.Errorf("%s deveria ser quorum", QueueProcess)
	}

	bound := map[[3]string]bool{}
	for _, b := range defs.Bindings {
		bound[[3]string{b.Source, b.Destination, b.RoutingKey}] = true
	}
	for _, want := range [][3]string{
		{ExchangeVideo, QueueProcess, RoutingKeyProcess},
		{ExchangeVideo, QueueFailed, RoutingKeyFailed},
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

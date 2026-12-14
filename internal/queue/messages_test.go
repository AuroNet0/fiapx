package queue

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

func TestNewProcessPublishing(t *testing.T) {
	id := uuid.New()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("BRT", -3*3600))

	msg, err := NewProcessPublishing(id, now)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if msg.ContentType != "application/json" {
		t.Errorf("content-type = %q", msg.ContentType)
	}
	if msg.DeliveryMode != amqp.Persistent {
		t.Errorf("delivery mode = %d, esperado persistente (2)", msg.DeliveryMode)
	}
	if msg.MessageId != id.String() {
		t.Errorf("message_id = %q, esperado %q", msg.MessageId, id)
	}
	if !msg.Timestamp.Equal(now) || msg.Timestamp.Location() != time.UTC {
		t.Errorf("timestamp = %v", msg.Timestamp)
	}

	var body map[string]any
	if err := json.Unmarshal(msg.Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 1 || body["video_id"] != id.String() {
		t.Errorf("corpo = %s, esperado só {\"video_id\": ...}", msg.Body)
	}
}

func TestNewProcessPublishingNilID(t *testing.T) {
	if _, err := NewProcessPublishing(uuid.Nil, time.Now()); err == nil {
		t.Error("video_id vazio deveria falhar")
	}
}

func TestDecodeProcessMessage(t *testing.T) {
	id := uuid.New()
	msg, err := NewProcessPublishing(id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeProcessMessage(msg.Body)
	if err != nil || got.VideoID != id {
		t.Errorf("DecodeProcessMessage = %+v, %v", got, err)
	}

	for _, bad := range []string{``, `{`, `{}`, `{"video_id":"nao-e-uuid"}`, `{"video_id":"00000000-0000-0000-0000-000000000000"}`} {
		if _, err := DecodeProcessMessage([]byte(bad)); err == nil {
			t.Errorf("DecodeProcessMessage(%q) deveria falhar", bad)
		}
	}
}

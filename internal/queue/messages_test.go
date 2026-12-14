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

func TestFailedMessageRoundTrip(t *testing.T) {
	failedAt := time.Date(2026, 12, 14, 10, 0, 0, 0, time.FixedZone("BRT", -3*3600))
	in := FailedMessage{
		VideoID:      uuid.New(),
		UserEmail:    "maria@example.com",
		OriginalName: "férias.mp4",
		Error:        "Não foi possível processar o vídeo.",
		FailedAt:     failedAt,
	}
	msg, err := NewFailedPublishing(in)
	if err != nil {
		t.Fatal(err)
	}
	if msg.ContentType != "application/json" || msg.DeliveryMode != amqp.Persistent || msg.MessageId != in.VideoID.String() {
		t.Errorf("propriedades = %+v", msg)
	}

	var raw map[string]any
	if err := json.Unmarshal(msg.Body, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"video_id", "user_email", "original_name", "error", "failed_at"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("campo %s ausente em %s", k, msg.Body)
		}
	}
	if raw["failed_at"] != "2026-12-14T13:00:00Z" {
		t.Errorf("failed_at deveria estar em UTC: %v", raw["failed_at"])
	}

	out, err := DecodeFailedMessage(msg.Body)
	if err != nil {
		t.Fatal(err)
	}
	if out.VideoID != in.VideoID || out.UserEmail != in.UserEmail || out.OriginalName != in.OriginalName ||
		out.Error != in.Error || !out.FailedAt.Equal(failedAt) {
		t.Errorf("ida e volta: %+v != %+v", out, in)
	}
}

func TestFailedMessageValidation(t *testing.T) {
	if _, err := NewFailedPublishing(FailedMessage{UserEmail: "a@b.com"}); err == nil {
		t.Error("sem video_id deveria falhar")
	}
	if _, err := NewFailedPublishing(FailedMessage{VideoID: uuid.New()}); err == nil {
		t.Error("sem user_email deveria falhar")
	}
	for _, bad := range []string{`{`, `{}`, `{"video_id":"` + uuid.NewString() + `"}`} {
		if _, err := DecodeFailedMessage([]byte(bad)); err == nil {
			t.Errorf("DecodeFailedMessage(%q) deveria falhar", bad)
		}
	}
}

package notify

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/queue"
)

var testFrom = &mail.Address{Name: "FIAP X", Address: "noreply@fiapx.local"}

func parse(t *testing.T, raw []byte) (*mail.Message, string) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("mensagem ilegível: %v\n%s", err, raw)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	return msg, string(body)
}

func decodeHeader(t *testing.T, v string) string {
	t.Helper()
	s, err := new(mime.WordDecoder).DecodeHeader(v)
	if err != nil {
		t.Fatalf("decodificar %q: %v", v, err)
	}
	return s
}

func TestComposeHeaders(t *testing.T) {
	date := time.Date(2026, 12, 14, 22, 37, 52, 0, time.UTC)
	raw, err := Compose(testFrom, Message{
		To:      "maria@example.com",
		Subject: "FIAP X: não foi possível processar o vídeo Férias ção.mp4",
		Body:    "Olá,\nMotivo: vídeo inválido.\n",
	}, date, "abc@fiapx.local")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("\r\n\r\n")) || bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) {
		t.Error("linhas deveriam terminar em CRLF")
	}
	msg, body := parse(t, raw)

	want := map[string]string{
		"From":                      `"FIAP X" <noreply@fiapx.local>`,
		"To":                        "maria@example.com",
		"Date":                      "Mon, 14 Dec 2026 22:37:52 +0000",
		"Message-Id":                "<abc@fiapx.local>",
		"Mime-Version":              "1.0",
		"Content-Type":              "text/plain; charset=UTF-8",
		"Content-Transfer-Encoding": "quoted-printable",
	}
	for k, v := range want {
		if got := msg.Header.Get(k); got != v {
			t.Errorf("%s = %q, esperado %q", k, got, v)
		}
	}
	rawSubject := msg.Header.Get("Subject")
	if !strings.HasPrefix(rawSubject, "=?utf-8?q?") {
		t.Errorf("assunto com acentos deveria vir codificado (RFC 2047 Q): %q", rawSubject)
	}
	if got := decodeHeader(t, rawSubject); got != "FIAP X: não foi possível processar o vídeo Férias ção.mp4" {
		t.Errorf("assunto decodificado = %q", got)
	}
	if body != "Olá,\r\nMotivo: vídeo inválido.\r\n" {
		t.Errorf("corpo = %q", body)
	}
}

func TestComposeASCIISubjectIsNotEncoded(t *testing.T) {
	raw, err := Compose(testFrom, Message{To: "a@b.com", Subject: "Hello", Body: "x"}, time.Now(), "id@x")
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := parse(t, raw); msg.Header.Get("Subject") != "Hello" {
		t.Errorf("Subject = %q", msg.Header.Get("Subject"))
	}
}

func TestHeaderInjectionInVideoName(t *testing.T) {
	ev := queue.FailedMessage{
		VideoID:      uuid.New(),
		UserEmail:    "maria@example.com",
		OriginalName: "x.mp4\r\nBcc: atacante@evil.com\r\nX-Injetado: sim\n\nCorpo falso",
		Error:        "Não foi possível processar o vídeo.",
		FailedAt:     time.Now(),
	}
	m, err := FailedVideoEmail(ev)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Compose(testFrom, m, time.Now(), "id@x")
	if err != nil {
		t.Fatal(err)
	}
	msg, body := parse(t, raw)
	for _, h := range []string{"Bcc", "X-Injetado"} {
		if v := msg.Header.Get(h); v != "" {
			t.Errorf("cabeçalho %s injetado: %q", h, v)
		}
	}
	if len(msg.Header) != 8 {
		t.Errorf("esperados 8 cabeçalhos, obtidos %d: %v", len(msg.Header), msg.Header)
	}
	subject := decodeHeader(t, msg.Header.Get("Subject"))
	if strings.ContainsAny(subject, "\r\n") || !strings.Contains(subject, "x.mp4Bcc: atacante@evil.com") {
		t.Errorf("assunto = %q (o nome deveria ficar numa única linha)", subject)
	}
	if strings.Contains(body, "\r\nBcc:") || strings.Contains(body, "\r\n\r\nCorpo falso") {
		t.Errorf("nome do arquivo quebrou linhas no corpo:\n%s", body)
	}
}

func TestInvalidRecipients(t *testing.T) {
	for _, to := range []string{
		"", "nao-e-email", "maria@example.com\r\nBcc: x@evil.com", "maria@example.com\nBcc: x@evil.com",
		"a@b.com, c@d.com",
	} {
		if _, err := ParseRecipient(to); !errors.Is(err, ErrInvalidRecipient) {
			t.Errorf("ParseRecipient(%q) = %v, esperado ErrInvalidRecipient", to, err)
		}
		if _, err := Compose(testFrom, Message{To: to, Subject: "s", Body: "b"}, time.Now(), "id@x"); !errors.Is(err, ErrInvalidRecipient) {
			t.Errorf("Compose(%q) = %v", to, err)
		}
	}
	got, err := ParseRecipient("Maria <maria@example.com>")
	if err != nil || got != "maria@example.com" {
		t.Errorf("ParseRecipient com nome = %q, %v", got, err)
	}
}

func TestComposeInvalidSender(t *testing.T) {
	m := Message{To: "a@b.com", Subject: "s", Body: "b"}
	if _, err := Compose(nil, m, time.Now(), "id"); err == nil {
		t.Error("remetente nulo deveria falhar")
	}
	if _, err := Compose(&mail.Address{Address: "x\r\nBcc: y@z.com"}, m, time.Now(), "id"); err == nil {
		t.Error("remetente com CRLF deveria falhar")
	}
	raw, err := Compose(&mail.Address{Name: "FIAP\r\nBcc: y@z.com", Address: "n@f.local"}, m, time.Now(), "id")
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := parse(t, raw); msg.Header.Get("Bcc") != "" {
		t.Error("nome do remetente injetou cabeçalho")
	}
}

func TestFailedVideoEmail(t *testing.T) {
	id := uuid.MustParse("ad0bc981-65fe-4314-ac60-c6546e22e396")
	m, err := FailedVideoEmail(queue.FailedMessage{
		VideoID:      id,
		UserEmail:    "maria@example.com",
		OriginalName: "Férias.mp4",
		Error:        "Não foi possível processar o vídeo. Verifique se o arquivo é um vídeo válido.",
		FailedAt:     time.Date(2026, 12, 14, 22, 37, 52, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.To != "maria@example.com" || m.Subject != "FIAP X: não foi possível processar o vídeo Férias.mp4" {
		t.Errorf("To/Subject = %q / %q", m.To, m.Subject)
	}
	for _, want := range []string{
		"Arquivo: Férias.mp4",
		"Data/hora: 14/12/2026 19:37:52 (horário de Brasília)", // UTC-3
		"Motivo: Não foi possível processar o vídeo. Verifique se o arquivo é um vídeo válido.",
		"ID do vídeo: " + id.String(),
		"envie o vídeo novamente",
	} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("corpo deveria conter %q:\n%s", want, m.Body)
		}
	}
}

func TestFailedVideoEmailFallbacks(t *testing.T) {
	m, err := FailedVideoEmail(queue.FailedMessage{VideoID: uuid.New(), UserEmail: "a@b.com", OriginalName: " \r\n "})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(m.Subject, "(sem nome)") || !strings.Contains(m.Body, "Motivo: Não foi possível processar o vídeo.") {
		t.Errorf("fallbacks: %q\n%s", m.Subject, m.Body)
	}
	if _, err := FailedVideoEmail(queue.FailedMessage{VideoID: uuid.New(), UserEmail: "inválido"}); !errors.Is(err, ErrInvalidRecipient) {
		t.Errorf("e-mail inválido: %v", err)
	}
}

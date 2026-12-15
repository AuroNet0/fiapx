package notify

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
	"unicode"
)

// ErrInvalidRecipient indica um destinatário que não é um endereço de e-mail
// válido. Repetir o envio não adianta.
var ErrInvalidRecipient = errors.New("notify: destinatário inválido")

// Message é um e-mail em texto puro.
type Message struct {
	To      string
	Subject string
	Body    string
}

// ParseRecipient valida o destinatário e devolve só o endereço (sem nome de
// exibição). CR/LF e afins tornam o endereço inválido.
func ParseRecipient(addr string) (string, error) {
	if strings.ContainsFunc(addr, unicode.IsControl) {
		return "", fmt.Errorf("%w: caracteres de controle", ErrInvalidRecipient)
	}
	a, err := mail.ParseAddress(addr)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidRecipient, err)
	}
	return a.Address, nil
}

// HeaderSafe remove CR, LF e demais caracteres de controle. Tudo que vai para
// um cabeçalho passa por aqui: sem quebra de linha não há como injetar
// cabeçalhos (Bcc etc.).
func HeaderSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// Compose monta o e-mail completo (cabeçalhos + corpo) em UTF-8, com o
// assunto codificado em RFC 2047 (Q) e o corpo em quoted-printable.
func Compose(from *mail.Address, m Message, date time.Time, messageID string) ([]byte, error) {
	if from == nil {
		return nil, errors.New("notify: remetente ausente")
	}
	to, err := ParseRecipient(m.To)
	if err != nil {
		return nil, err
	}
	sender := &mail.Address{Name: HeaderSafe(from.Name), Address: from.Address}
	if _, err := mail.ParseAddress(sender.Address); err != nil || strings.ContainsFunc(sender.Address, unicode.IsControl) {
		return nil, fmt.Errorf("notify: remetente inválido: %q", from.Address)
	}

	var buf bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	header("From", sender.String()) // String() já codifica o nome em RFC 2047
	header("To", to)
	header("Subject", mime.QEncoding.Encode("utf-8", HeaderSafe(m.Subject)))
	header("Date", date.Format(time.RFC1123Z))
	header("Message-ID", "<"+HeaderSafe(messageID)+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=UTF-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	buf.WriteString("\r\n")

	qp := quotedprintable.NewWriter(&buf)
	if _, err := qp.Write([]byte(strings.ReplaceAll(m.Body, "\r\n", "\n"))); err != nil {
		return nil, fmt.Errorf("notify: codificar corpo: %w", err)
	}
	if err := qp.Close(); err != nil {
		return nil, fmt.Errorf("notify: codificar corpo: %w", err)
	}
	return buf.Bytes(), nil
}

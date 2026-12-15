package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/config"
)

// Sender envia um e-mail.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SMTPSender envia e-mails com net/smtp. Sem SMTP_USERNAME não autentica
// (Mailpit); com usuário usa AUTH PLAIN, e STARTTLS quando o servidor oferece.
type SMTPSender struct {
	host     string
	addr     string
	username string
	password string
	from     *mail.Address
	timeout  time.Duration
	now      func() time.Time
	newID    func() string
}

// NewSMTPSender valida a configuração e cria o sender.
func NewSMTPSender(cfg config.SMTPConfig) (*SMTPSender, error) {
	if cfg.Host == "" {
		return nil, errors.New("notify: SMTP_HOST vazio")
	}
	if cfg.Timeout <= 0 {
		return nil, fmt.Errorf("notify: timeout SMTP inválido: %s", cfg.Timeout)
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, fmt.Errorf("notify: SMTP_FROM inválido: %w", err)
	}
	domain := "fiapx.local"
	if i := strings.LastIndex(from.Address, "@"); i >= 0 {
		domain = from.Address[i+1:]
	}
	return &SMTPSender{
		host:     cfg.Host,
		addr:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		username: cfg.Username,
		password: cfg.Password,
		from:     from,
		timeout:  cfg.Timeout,
		now:      func() time.Time { return time.Now().In(saoPaulo) },
		newID:    func() string { return uuid.NewString() + "@" + domain },
	}, nil
}

// Send monta e envia o e-mail. O timeout vale para a conexão e para toda a
// conversa SMTP; cancelar ctx interrompe o envio.
func (s *SMTPSender) Send(ctx context.Context, m Message) error {
	msg, err := Compose(s.from, m, s.now(), s.newID())
	if err != nil {
		return err
	}
	to, err := ParseRecipient(m.To)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", s.addr)
	if err != nil {
		return fmt.Errorf("smtp: conectar em %s: %w", s.addr, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return errors.Join(fmt.Errorf("smtp: definir prazo: %w", err), conn.Close())
		}
	}
	// Cancelamento do contexto fecha a conexão e destrava leituras/escritas.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return errors.Join(fmt.Errorf("smtp: saudação: %w", err), conn.Close())
	}
	if err := s.converse(c, to, msg); err != nil {
		// O erro da conversa é o que importa; o de fechar só complementa.
		return errors.Join(err, ignoreClosed(c.Close()))
	}
	return nil
}

func (s *SMTPSender) converse(c *smtp.Client, to string, msg []byte) error {
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("smtp: STARTTLS: %w", err)
		}
	}
	if s.username != "" {
		if err := c.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return fmt.Errorf("smtp: autenticar: %w", err)
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return fmt.Errorf("smtp: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp: RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp: DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return errors.Join(fmt.Errorf("smtp: escrever mensagem: %w", err), w.Close())
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: finalizar mensagem: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("smtp: QUIT: %w", err)
	}
	return nil
}

func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

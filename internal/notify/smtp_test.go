package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AuroNet0/fiapx/internal/config"
)

// fakeSMTP é um servidor SMTP mínimo, em memória, para testar o SMTPSender.
type fakeSMTP struct {
	ln          net.Listener
	requireAuth bool
	rcptCode    int  // 0 = 250
	mailCode    int  // 0 = 250
	dataCode    int  // 0 = 354 (aceita o DATA)
	authCode    int  // 0 = 235
	silent      bool // aceita a conexão e não responde (testa timeout)

	mu   sync.Mutex
	auth string
	from string
	rcpt string
	data string
}

// newFakeSMTP sobe o servidor falso. As opções são aplicadas antes de aceitar
// conexões (alterar os campos depois seria uma corrida com a goroutine).
func newFakeSMTP(t *testing.T, opts ...func(*fakeSMTP)) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln}
	for _, opt := range opts {
		opt(s)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *fakeSMTP) cfg() config.SMTPConfig {
	host, port, _ := net.SplitHostPort(s.ln.Addr().String())
	p, _ := strconv.Atoi(port)
	return config.SMTPConfig{Host: host, Port: p, From: "FIAP X <noreply@fiapx.local>", Timeout: 2 * time.Second}
}

func (s *fakeSMTP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }() // fim da sessão; o cliente pode já ter fechado
	if s.silent {
		_, _ = bufio.NewReader(conn).ReadByte() // espera o cliente desistir
		return
	}
	tp := textproto.NewConn(conn)
	reply := func(line string) { _ = tp.PrintfLine("%s", line) }
	reply("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		arg := strings.TrimSpace(strings.TrimPrefix(line, strings.SplitN(line, " ", 2)[0]))
		s.mu.Lock()
		switch cmd {
		case "EHLO", "HELO":
			if s.requireAuth {
				reply("250-fake")
				reply("250 AUTH PLAIN")
			} else {
				reply("250 fake")
			}
		case "AUTH":
			parts := strings.Fields(arg)
			dec, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			s.auth = string(dec)
			if s.authCode != 0 {
				reply(strconv.Itoa(s.authCode) + " credenciais inválidas")
			} else {
				reply("235 ok")
			}
		case "MAIL":
			s.from = arg
			if s.mailCode != 0 {
				reply(strconv.Itoa(s.mailCode) + " remetente recusado")
			} else {
				reply("250 ok")
			}
		case "RCPT":
			s.rcpt = arg
			if s.rcptCode != 0 {
				reply(strconv.Itoa(s.rcptCode) + " recusado")
			} else {
				reply("250 ok")
			}
		case "DATA":
			if s.dataCode != 0 {
				reply(strconv.Itoa(s.dataCode) + " recusado")
				break
			}
			reply("354 manda")
			s.mu.Unlock()
			b, err := tp.ReadDotBytes()
			s.mu.Lock()
			if err != nil {
				s.mu.Unlock()
				return
			}
			s.data = string(b)
			reply("250 ok")
		case "QUIT":
			reply("221 tchau")
			s.mu.Unlock()
			return
		default:
			reply("250 ok")
		}
		s.mu.Unlock()
	}
}

func (s *fakeSMTP) snapshot() (auth, from, rcpt, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth, s.from, s.rcpt, s.data
}

var testMsg = Message{To: "maria@example.com", Subject: "FIAP X: vídeo", Body: "Olá\n.\nlinha com ponto\n"}

func TestSMTPSendWithoutAuth(t *testing.T) {
	srv := newFakeSMTP(t)
	s, err := NewSMTPSender(srv.cfg())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testMsg); err != nil {
		t.Fatal(err)
	}
	auth, from, rcpt, data := srv.snapshot()
	if auth != "" {
		t.Error("não deveria autenticar sem SMTP_USERNAME")
	}
	if from != "FROM:<noreply@fiapx.local>" || rcpt != "TO:<maria@example.com>" {
		t.Errorf("MAIL/RCPT = %q / %q", from, rcpt)
	}
	if !strings.Contains(data, " -0300\n") {
		t.Errorf("Date deveria estar no fuso de São Paulo:\n%s", data)
	}
	for _, want := range []string{"Subject: =?utf-8?q?FIAP_X:_v=C3=ADdeo?=", "To: maria@example.com", "Message-ID: <", "@fiapx.local>", "\n.\nlinha com ponto"} {
		if !strings.Contains(data, want) {
			t.Errorf("DATA deveria conter %q:\n%s", want, data)
		}
	}
}

func TestSMTPSendWithPlainAuth(t *testing.T) {
	srv := newFakeSMTP(t, func(s *fakeSMTP) { s.requireAuth = true })
	cfg := srv.cfg()
	cfg.Username, cfg.Password = "usuario", "segredo"
	s, err := NewSMTPSender(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), testMsg); err != nil {
		t.Fatal(err)
	}
	if auth, _, _, _ := srv.snapshot(); auth != "\x00usuario\x00segredo" {
		t.Errorf("AUTH PLAIN = %q", auth)
	}
}

func TestSMTPSendErrors(t *testing.T) {
	t.Run("servidor recusa o destinatário", func(t *testing.T) {
		srv := newFakeSMTP(t, func(s *fakeSMTP) { s.rcptCode = 451 })
		s, _ := NewSMTPSender(srv.cfg())
		err := s.Send(context.Background(), testMsg)
		if err == nil || !strings.Contains(err.Error(), "RCPT TO") {
			t.Errorf("erro = %v", err)
		}
	})
	t.Run("servidor fora do ar", func(t *testing.T) {
		srv := newFakeSMTP(t)
		cfg := srv.cfg()
		_ = srv.ln.Close()
		s, _ := NewSMTPSender(cfg)
		if err := s.Send(context.Background(), testMsg); err == nil || !strings.Contains(err.Error(), "conectar") {
			t.Errorf("erro = %v", err)
		}
	})
	t.Run("servidor mudo respeita o timeout", func(t *testing.T) {
		srv := newFakeSMTP(t, func(s *fakeSMTP) { s.silent = true })
		cfg := srv.cfg()
		cfg.Timeout = 200 * time.Millisecond
		s, _ := NewSMTPSender(cfg)
		start := time.Now()
		err := s.Send(context.Background(), testMsg)
		if err == nil || time.Since(start) > 2*time.Second {
			t.Errorf("erro = %v após %s", err, time.Since(start))
		}
	})
	t.Run("contexto cancelado interrompe", func(t *testing.T) {
		srv := newFakeSMTP(t, func(s *fakeSMTP) { s.silent = true })
		cfg := srv.cfg()
		cfg.Timeout = time.Minute
		s, _ := NewSMTPSender(cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		if err := s.Send(ctx, testMsg); err == nil || time.Since(start) > 2*time.Second {
			t.Errorf("erro = %v após %s", err, time.Since(start))
		}
	})
	t.Run("destinatário inválido nem conecta", func(t *testing.T) {
		srv := newFakeSMTP(t)
		s, _ := NewSMTPSender(srv.cfg())
		err := s.Send(context.Background(), Message{To: "x\r\nBcc: y@z.com", Subject: "s", Body: "b"})
		if !errors.Is(err, ErrInvalidRecipient) {
			t.Errorf("erro = %v", err)
		}
		if _, from, _, _ := srv.snapshot(); from != "" {
			t.Error("não deveria ter conversado com o servidor")
		}
	})
}

func TestNewSMTPSenderValidation(t *testing.T) {
	ok := config.SMTPConfig{Host: "mailpit", Port: 1025, From: "FIAP X <noreply@fiapx.local>", Timeout: time.Second}
	for name, mutate := range map[string]func(*config.SMTPConfig){
		"host vazio":     func(c *config.SMTPConfig) { c.Host = "" },
		"timeout zero":   func(c *config.SMTPConfig) { c.Timeout = 0 },
		"remetente ruim": func(c *config.SMTPConfig) { c.From = "não é e-mail" },
	} {
		cfg := ok
		mutate(&cfg)
		if _, err := NewSMTPSender(cfg); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
	if _, err := NewSMTPSender(ok); err != nil {
		t.Errorf("config válida: %v", err)
	}
}

func TestSMTPServerRejections(t *testing.T) {
	tests := []struct {
		name   string
		srvOpt func(*fakeSMTP)
		cfgOpt func(*config.SMTPConfig)
		step   string
	}{
		{"remetente recusado", func(s *fakeSMTP) { s.mailCode = 550 }, nil, "MAIL FROM"},
		{"DATA recusado", func(s *fakeSMTP) { s.dataCode = 554 }, nil, "DATA"},
		{"autenticação recusada",
			func(s *fakeSMTP) { s.requireAuth, s.authCode = true, 535 },
			func(cfg *config.SMTPConfig) { cfg.Username, cfg.Password = "usuario", "errada" },
			"autenticar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeSMTP(t, tt.srvOpt)
			cfg := srv.cfg()
			if tt.cfgOpt != nil {
				tt.cfgOpt(&cfg)
			}
			s, err := NewSMTPSender(cfg)
			if err != nil {
				t.Fatal(err)
			}
			err = s.Send(context.Background(), testMsg)
			if err == nil || !strings.Contains(err.Error(), tt.step) {
				t.Errorf("erro = %v, esperado falha em %s", err, tt.step)
			}
		})
	}
}

func TestIgnoreClosed(t *testing.T) {
	if ignoreClosed(net.ErrClosed) != nil || ignoreClosed(nil) != nil {
		t.Error("net.ErrClosed e nil deveriam ser ignorados")
	}
	other := errors.New("outro")
	if !errors.Is(ignoreClosed(other), other) {
		t.Error("outros erros deveriam ser mantidos")
	}
}

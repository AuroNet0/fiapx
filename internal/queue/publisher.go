package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// ConnectOptions controla as tentativas de conexão na subida do serviço.
type ConnectOptions struct {
	Attempts int
	Delay    time.Duration
}

// DefaultConnectOptions dá ao RabbitMQ cerca de 30 segundos para ficar pronto.
var DefaultConnectOptions = ConnectOptions{Attempts: 15, Delay: 2 * time.Second}

// DefaultConfirmTimeout é quanto Publish espera pelo ack do broker.
const DefaultConfirmTimeout = 5 * time.Second

// dialTimeout limita a conexão (DNS + TCP + handshake), para que /readyz e
// uploads falhem rápido quando o broker estiver fora.
const dialTimeout = 3 * time.Second

var (
	// ErrNotConfirmed indica que o broker recusou (nack) a mensagem.
	ErrNotConfirmed = errors.New("queue: mensagem não confirmada pelo broker")
	// ErrUnroutable indica que nenhuma fila recebeu a mensagem.
	ErrUnroutable = errors.New("queue: mensagem sem fila de destino")
)

// Publisher publica mensagens com publisher confirms. É seguro para uso
// concorrente: as publicações são serializadas por um mutex, e se a conexão
// ou o canal caírem são reabertos na próxima publicação.
type Publisher struct {
	url            string
	log            *slog.Logger
	confirmTimeout time.Duration
	exchange       string

	mu      sync.Mutex
	conn    *amqp.Connection
	ch      *amqp.Channel
	returns chan amqp.Return
	closed  bool
}

// NewPublisher conecta ao RabbitMQ (com tentativas) e prepara o canal.
func NewPublisher(ctx context.Context, url string, opts ConnectOptions, log *slog.Logger) (*Publisher, error) {
	p := &Publisher{
		url:            url,
		log:            log,
		confirmTimeout: DefaultConfirmTimeout,
		exchange:       ExchangeVideo,
	}
	if opts.Attempts < 1 {
		opts.Attempts = 1
	}
	var lastErr error
	for attempt := 1; attempt <= opts.Attempts; attempt++ {
		p.mu.Lock()
		lastErr = p.ensureChannel()
		p.mu.Unlock()
		if lastErr == nil {
			return p, nil
		}
		if attempt == opts.Attempts {
			break
		}
		log.Warn("RabbitMQ indisponível, tentando novamente",
			"attempt", attempt, "max_attempts", opts.Attempts, "error", lastErr)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("conectar ao RabbitMQ: %w", ctx.Err())
		case <-time.After(opts.Delay):
		}
	}
	return nil, fmt.Errorf("conectar ao RabbitMQ após %d tentativas: %w", opts.Attempts, lastErr)
}

// PublishProcess publica o job de processamento do vídeo e só retorna nil
// depois do ack do broker (ou erro após o timeout de confirmação).
func (p *Publisher) PublishProcess(ctx context.Context, videoID uuid.UUID) error {
	msg, err := NewProcessPublishing(videoID, time.Now())
	if err != nil {
		return err
	}
	return p.publish(ctx, RoutingKeyProcess, msg)
}

// PublishFailed publica o evento video.failed (com confirmação do broker).
func (p *Publisher) PublishFailed(ctx context.Context, m FailedMessage) error {
	msg, err := NewFailedPublishing(m)
	if err != nil {
		return err
	}
	return p.publish(ctx, RoutingKeyFailed, msg)
}

func (p *Publisher) publish(ctx context.Context, routingKey string, msg amqp.Publishing) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.ensureChannel(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, p.confirmTimeout)
	defer cancel()

	// mandatory=true: se nenhuma fila estiver ligada à routing key, o broker
	// devolve a mensagem (basic.return) antes do ack.
	dc, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, p.exchange, routingKey, true, false, msg)
	if err != nil {
		p.resetLocked()
		return fmt.Errorf("queue: publicar: %w", err)
	}
	acked, err := dc.WaitContext(ctx)
	if err != nil {
		// Sem confirmação não dá para saber o estado do canal: recomeça.
		p.resetLocked()
		return fmt.Errorf("queue: aguardar confirmação: %w", err)
	}
	if !acked {
		return ErrNotConfirmed
	}
	select {
	case ret := <-p.returns:
		return fmt.Errorf("%w (%d %s)", ErrUnroutable, ret.ReplyCode, ret.ReplyText)
	default:
	}
	return nil
}

// Ping verifica (e se preciso restabelece) a conexão. Usado no /readyz.
func (p *Publisher) Ping(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ensureChannel()
}

// Close fecha canal e conexão.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	var errs []error
	if p.ch != nil && !p.ch.IsClosed() {
		errs = append(errs, p.ch.Close())
	}
	if p.conn != nil && !p.conn.IsClosed() {
		errs = append(errs, p.conn.Close())
	}
	p.ch, p.conn = nil, nil
	return errors.Join(errs...)
}

// ensureChannel garante conexão e canal (em modo confirm) abertos.
// Precisa ser chamado com p.mu travado.
func (p *Publisher) ensureChannel() error {
	if p.closed {
		return errors.New("queue: publisher fechado")
	}
	if p.conn != nil && !p.conn.IsClosed() && p.ch != nil && !p.ch.IsClosed() {
		return nil
	}
	p.resetLocked()

	conn, err := amqp.DialConfig(p.url, amqp.Config{
		Heartbeat:  10 * time.Second,
		Dial:       amqp.DefaultDial(dialTimeout),
		Properties: amqp.Table{"connection_name": "fiapx-publisher"},
	})
	if err != nil {
		return fmt.Errorf("queue: conectar: %w", err)
	}
	ch, err := conn.Channel()
	if err != nil {
		return errors.Join(fmt.Errorf("queue: abrir canal: %w", err), conn.Close())
	}
	if err := ch.Confirm(false); err != nil {
		return errors.Join(fmt.Errorf("queue: ativar confirms: %w", err), ch.Close(), conn.Close())
	}
	// Buffer 1: só há uma publicação por vez (mutex), e o return chega antes
	// do ack correspondente.
	p.returns = ch.NotifyReturn(make(chan amqp.Return, 1))
	p.conn, p.ch = conn, ch
	if p.log != nil {
		p.log.Info("conectado ao RabbitMQ")
	}
	return nil
}

// resetLocked descarta canal e conexão atuais (ignorando erros de fechamento
// de recursos que já estão quebrados).
func (p *Publisher) resetLocked() {
	if p.ch != nil && !p.ch.IsClosed() {
		if err := p.ch.Close(); err != nil && p.log != nil {
			p.log.Debug("fechar canal antigo", "error", err)
		}
	}
	if p.conn != nil && !p.conn.IsClosed() {
		if err := p.conn.Close(); err != nil && p.log != nil {
			p.log.Debug("fechar conexão antiga", "error", err)
		}
	}
	p.ch, p.conn, p.returns = nil, nil, nil
}

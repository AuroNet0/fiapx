package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Delivery abstrai uma mensagem recebida, para que o handler possa ser
// testado sem RabbitMQ.
type Delivery interface {
	// Body é o corpo da mensagem.
	Body() []byte
	// Attempt é o número desta entrega (1 = primeira), calculado a partir do
	// header x-delivery-count da fila quorum.
	Attempt() int
	// Ack confirma o processamento: a mensagem sai da fila.
	Ack() error
	// Retry devolve a mensagem para a fila contando uma tentativa. Ao exceder
	// o x-delivery-limit da fila, o broker a envia para a DLQ.
	Retry() error
	// Reject descarta a mensagem sem requeue: ela vai para a DLQ.
	Reject() error
}

// HandlerFunc processa uma entrega. É responsável por chamar exatamente um
// entre Ack, Retry e Reject. Se não chamar nenhum (ex.: ctx cancelado no
// desligamento), a mensagem volta para a fila quando o canal fechar.
type HandlerFunc func(ctx context.Context, d Delivery)

// ConsumerConfig configura o consumer.
type ConsumerConfig struct {
	URL   string
	Queue string
	// Concurrency é o número de goroutines e também o prefetch (Qos).
	Concurrency int
	// ShutdownTimeout é quanto esperar os jobs em andamento no desligamento.
	ShutdownTimeout time.Duration
	// MinBackoff e MaxBackoff controlam a espera entre reconexões.
	MinBackoff time.Duration
	MaxBackoff time.Duration
	// Name identifica a conexão na interface do RabbitMQ.
	Name string
}

// Consumer consome uma fila com ack manual, processando até Concurrency
// mensagens em paralelo, e reconecta sozinho se a conexão cair.
type Consumer struct {
	cfg    ConsumerConfig
	handle HandlerFunc
	log    *slog.Logger
}

// NewConsumer cria o consumer.
func NewConsumer(cfg ConsumerConfig, handle HandlerFunc, log *slog.Logger) (*Consumer, error) {
	if cfg.URL == "" || cfg.Queue == "" || handle == nil || log == nil {
		return nil, errors.New("queue: configuração do consumer incompleta")
	}
	if cfg.Concurrency < 1 {
		return nil, fmt.Errorf("queue: concorrência deve ser maior que zero: %d", cfg.Concurrency)
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = 30 * time.Second
	}
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = time.Second
	}
	if cfg.MaxBackoff < cfg.MinBackoff {
		cfg.MaxBackoff = 30 * time.Second
	}
	if cfg.Name == "" {
		cfg.Name = "fiapx-consumer"
	}
	return &Consumer{cfg: cfg, handle: handle, log: log}, nil
}

// Run consome até ctx ser cancelado. Quedas de conexão são tratadas com
// reconexão e backoff exponencial, sem encerrar o processo. No cancelamento,
// para de receber mensagens e espera os jobs em andamento até
// ShutdownTimeout; os que não terminarem são cancelados e, sem ack, voltam
// para a fila.
func (c *Consumer) Run(ctx context.Context) error {
	// Os jobs não usam ctx diretamente: o SIGTERM não deve matar o ffmpeg na
	// hora, só depois do ShutdownTimeout.
	jobCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	backoff := c.cfg.MinBackoff
	for {
		started, err := c.session(ctx, jobCtx, cancelJobs)
		if ctx.Err() != nil {
			return nil
		}
		if started {
			backoff = c.cfg.MinBackoff
		}
		c.log.Warn("conexão com o RabbitMQ indisponível; tentando de novo",
			"error", err, "retry_in", backoff.String())
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, c.cfg.MaxBackoff)
	}
}

// session abre conexão e canal, consome até a conexão cair ou ctx ser
// cancelado. started indica se o consumo chegou a começar.
func (c *Consumer) session(ctx, jobCtx context.Context, cancelJobs context.CancelFunc) (started bool, err error) {
	conn, err := amqp.DialConfig(c.cfg.URL, amqp.Config{
		Heartbeat:  10 * time.Second,
		Dial:       amqp.DefaultDial(dialTimeout),
		Properties: amqp.Table{"connection_name": c.cfg.Name},
	})
	if err != nil {
		return false, fmt.Errorf("conectar: %w", err)
	}
	defer func() {
		if !conn.IsClosed() {
			if cerr := conn.Close(); cerr != nil {
				c.log.Debug("fechar conexão", "error", cerr)
			}
		}
	}()

	ch, err := conn.Channel()
	if err != nil {
		return false, fmt.Errorf("abrir canal: %w", err)
	}
	if err := ch.Qos(c.cfg.Concurrency, 0, false); err != nil {
		return false, fmt.Errorf("configurar prefetch: %w", err)
	}
	connClosed := conn.NotifyClose(make(chan *amqp.Error, 1))
	chClosed := ch.NotifyClose(make(chan *amqp.Error, 1))

	tag := c.cfg.Name
	deliveries, err := ch.Consume(c.cfg.Queue, tag, false, false, false, false, nil)
	if err != nil {
		return false, fmt.Errorf("consumir %s: %w", c.cfg.Queue, err)
	}
	c.log.Info("consumindo fila", "queue", c.cfg.Queue, "concurrency", c.cfg.Concurrency)

	var wg sync.WaitGroup
	for range c.cfg.Concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range deliveries {
				if ctx.Err() != nil {
					// Desligando: não começa jobs novos; devolve para a fila. Aqui o
					// nack é intencional: a devolução não conta como tentativa.
					if err := d.Nack(false, true); err != nil {
						c.log.Debug("devolver mensagem no desligamento", "error", err)
					}
					continue
				}
				c.handle(jobCtx, amqpDelivery{d})
			}
		}()
	}
	workersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(workersDone)
	}()

	select {
	case <-ctx.Done():
		c.log.Info("desligando: parando o consumo e aguardando jobs em andamento",
			"timeout", c.cfg.ShutdownTimeout.String())
		if err := ch.Cancel(tag, false); err != nil {
			c.log.Warn("cancelar consumo", "error", err)
		}
		c.waitJobs(workersDone, cancelJobs)
		return true, nil
	case amqpErr := <-connClosed:
		return true, closedError("conexão encerrada", amqpErr)
	case amqpErr := <-chClosed:
		return true, closedError("canal encerrado", amqpErr)
	case <-workersDone:
		return true, errors.New("consumo encerrado pelo broker")
	}
}

func (c *Consumer) waitJobs(done <-chan struct{}, cancelJobs context.CancelFunc) {
	select {
	case <-done:
		c.log.Info("jobs em andamento concluídos")
		return
	case <-time.After(c.cfg.ShutdownTimeout):
	}
	c.log.Warn("tempo de desligamento esgotado; cancelando jobs (as mensagens voltam para a fila)")
	cancelJobs()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		c.log.Warn("jobs não responderam ao cancelamento")
	}
}

// amqpDelivery adapta amqp.Delivery à interface Delivery.
type amqpDelivery struct{ d amqp.Delivery }

func (a amqpDelivery) Body() []byte { return a.d.Body }
func (a amqpDelivery) Attempt() int { return AttemptFromHeaders(a.d.Headers) }
func (a amqpDelivery) Ack() error   { return a.d.Ack(false) }

// Retry usa basic.reject com requeue, e não basic.nack: no RabbitMQ 4.x só o
// reject conta como entrega falha (incrementa x-delivery-count e respeita o
// x-delivery-limit). O nack com requeue é tratado como devolução simples e não
// conta, o que faria o job ser repetido para sempre.
func (a amqpDelivery) Retry() error  { return a.d.Reject(true) }
func (a amqpDelivery) Reject() error { return a.d.Reject(false) }

// AttemptFromHeaders devolve o número da entrega (1 = primeira) a partir do
// header x-delivery-count, que a fila quorum adiciona a partir da segunda
// entrega (valor = entregas anteriores devolvidas).
func AttemptFromHeaders(h amqp.Table) int {
	v, ok := h["x-delivery-count"]
	if !ok {
		return 1
	}
	var n int64
	switch x := v.(type) {
	case int64:
		n = x
	case int32:
		n = int64(x)
	case int16:
		n = int64(x)
	case int8:
		n = int64(x)
	case int:
		n = int64(x)
	case uint8:
		n = int64(x)
	case uint16:
		n = int64(x)
	case uint32:
		n = int64(x)
	default:
		return 1
	}
	if n < 0 {
		return 1
	}
	return int(n) + 1
}

// closedError descreve o fechamento da conexão ou do canal. O RabbitMQ manda
// nil quando o fechamento é limpo (sem *amqp.Error).
func closedError(what string, amqpErr *amqp.Error) error {
	if amqpErr == nil {
		return errors.New(what)
	}
	return fmt.Errorf("%s: %w", what, amqpErr)
}

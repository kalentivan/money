// Package rmq содержит адаптеры брокера сообщений. Помимо входящих consumer'ов
// (error_policy.go), здесь живёт outbox-relay: фоновый процесс, который читает
// неопубликованные события из PostgreSQL и отправляет их в RabbitMQ.
package rmq

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
)

const (
	defaultRelayInterval       = 200 * time.Millisecond
	defaultRelayBatchSize      = 100
	defaultRelayMaxAttempts    = 10
	defaultRelayBaseBackoff    = time.Second
	defaultRelayMaxBackoff     = time.Minute
	defaultRelayPublishTimeout = 5 * time.Second
)

// publisher — минимальный контракт канала RabbitMQ, необходимый relay.
// *amqp.Channel удовлетворяет ему; в тестах используется фейк.
type publisher interface {
	PublishWithContext(
		ctx context.Context,
		exchange, key string,
		mandatory, immediate bool,
		msg amqp.Publishing,
	) error
}

// outboxStore — чтение и отметка состояния outbox. Реализация просто
// делегирует функциям из adapters/out/postgres; отдельного репозитория нет.
type outboxStore interface {
	ClaimOutboxBatch(ctx context.Context, now time.Time, limit int) ([]pgadapter.OutboxRow, error)
	MarkOutboxPublished(ctx context.Context, id int64, at time.Time) error
	MarkOutboxFailed(ctx context.Context, id int64, next time.Time) error
}

type pgOutboxStore struct {
	db pgadapter.DB
}

func (s pgOutboxStore) ClaimOutboxBatch(ctx context.Context, now time.Time, limit int) ([]pgadapter.OutboxRow, error) {
	return pgadapter.ClaimOutboxBatch(ctx, s.db, now, limit)
}

func (s pgOutboxStore) MarkOutboxPublished(ctx context.Context, id int64, at time.Time) error {
	return pgadapter.MarkOutboxPublished(ctx, s.db, id, at)
}

func (s pgOutboxStore) MarkOutboxFailed(ctx context.Context, id int64, next time.Time) error {
	return pgadapter.MarkOutboxFailed(ctx, s.db, id, next)
}

// Config — настройки Relay. Нули заменяются разумными значениями по умолчанию.
type Config struct {
	Exchange       string
	Interval       time.Duration
	BatchSize      int
	MaxAttempts    int32
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
	PublishTimeout time.Duration
	Logger         *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.Interval <= 0 {
		c.Interval = defaultRelayInterval
	}
	if c.BatchSize <= 0 {
		c.BatchSize = defaultRelayBatchSize
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = defaultRelayMaxAttempts
	}
	if c.BaseBackoff <= 0 {
		c.BaseBackoff = defaultRelayBaseBackoff
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = defaultRelayMaxBackoff
	}
	if c.MaxBackoff < c.BaseBackoff {
		c.MaxBackoff = c.BaseBackoff
	}
	if c.PublishTimeout <= 0 {
		c.PublishTimeout = defaultRelayPublishTimeout
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

// Relay публикует записи outbox в topic exchange. Routing key совпадает с
// message_type, поэтому каждый консьюмер может подписаться только на нужные
// ему события.
type Relay struct {
	store outboxStore
	pub   publisher
	cfg   Config
	now   func() time.Time
	log   *slog.Logger
}

// NewRelay создаёт relay поверх пула PostgreSQL и канала RabbitMQ.
func NewRelay(db pgadapter.DB, ch *amqp.Channel, cfg Config) (*Relay, error) {
	if db == nil {
		return nil, fmt.Errorf("rmq relay: не передан db")
	}
	if ch == nil {
		return nil, fmt.Errorf("rmq relay: не передан rabbitmq channel")
	}
	return newRelay(pgOutboxStore{db: db}, ch, cfg, time.Now)
}

func newRelay(store outboxStore, pub publisher, cfg Config, now func() time.Time) (*Relay, error) {
	if store == nil {
		return nil, fmt.Errorf("rmq relay: не передан outbox store")
	}
	if pub == nil {
		return nil, fmt.Errorf("rmq relay: не передан publisher")
	}
	if cfg.Exchange == "" {
		return nil, fmt.Errorf("rmq relay: пустой exchange")
	}
	if now == nil {
		now = time.Now
	}

	cfg = cfg.withDefaults()
	return &Relay{store: store, pub: pub, cfg: cfg, now: now, log: cfg.Logger}, nil
}

// Run запускает бесконечный цикл публикации. Первый проход выполняется
// сразу, затем — по ticker'у. Ошибки чтения БД считаются временными и
// логируются: временный сбой PostgreSQL не должен ронять весь backend.
// При отмене ctx возвращается nil, чтобы errgroup корректно завершался по SIGTERM.
func (r *Relay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return nil
		}
		if err := r.tick(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			r.log.Warn("outbox relay: ошибка прохода", slog.Any("error", err))
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce выполняет один проход чтения и публикации. Полезно для тестов
// и ручного прогрева очереди; Run использует его в цикле.
func (r *Relay) RunOnce(ctx context.Context) error {
	return r.tick(ctx)
}

func (r *Relay) tick(ctx context.Context) error {
	now := r.now()
	rows, err := r.store.ClaimOutboxBatch(ctx, now, r.cfg.BatchSize)
	if err != nil {
		return fmt.Errorf("чтение outbox: %w", err)
	}

	for _, row := range rows {
		if ctx.Err() != nil {
			return nil
		}
		if err := r.publishOne(ctx, row, now); err != nil {
			return err
		}
	}
	return nil
}

func (r *Relay) publishOne(ctx context.Context, row pgadapter.OutboxRow, now time.Time) error {
	msg := amqp.Publishing{
		MessageId:    row.MessageID.String(),
		ContentType:  "application/json",
		Body:         row.Payload,
		DeliveryMode: amqp.Persistent,
		Timestamp:    row.CreatedAt,
		Headers: amqp.Table{
			"message_type": row.EventType,
		},
	}

	pubCtx, cancel := context.WithTimeout(ctx, r.cfg.PublishTimeout)
	defer cancel()

	if err := r.pub.PublishWithContext(pubCtx, r.cfg.Exchange, row.EventType, false, false, msg); err != nil {
		if ctx.Err() != nil {
			return nil
		}

		attempts := row.Attempts + 1
		next := pgadapter.NextOutboxAvailableAt(attempts, r.cfg.BaseBackoff, r.cfg.MaxBackoff, now)
		if attempts >= r.cfg.MaxAttempts {
			r.log.Warn("outbox relay: лимит попыток исчерпан, событие остаётся в outbox",
				slog.Int64("outbox.id", row.ID),
				slog.String("message_id", row.MessageID.String()),
				slog.Int("attempts", int(attempts)),
				slog.Any("error", err),
			)
		} else {
			r.log.Warn("outbox relay: публикация не удалась, повтор позже",
				slog.Int64("outbox.id", row.ID),
				slog.String("message_id", row.MessageID.String()),
				slog.Int("attempts", int(attempts)),
				slog.Time("next_attempt", next),
				slog.Any("error", err),
			)
		}
		if markErr := r.store.MarkOutboxFailed(ctx, row.ID, next); markErr != nil {
			return fmt.Errorf("отметка неудачной публикации outbox %d: %w (publish: %v)", row.ID, markErr, err)
		}
		return nil
	}

	if err := r.store.MarkOutboxPublished(ctx, row.ID, now); err != nil {
		return fmt.Errorf("отметка публикации outbox %d: %w", row.ID, err)
	}
	r.log.Debug("outbox relay: событие опубликовано",
		slog.Int64("outbox.id", row.ID),
		slog.String("message_id", row.MessageID.String()),
		slog.String("routing_key", row.EventType),
	)
	return nil
}

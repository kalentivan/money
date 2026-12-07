package rmq

import (
	"context"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/rabbit"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"log"
	"time"
)

type Publisher struct {
	URL  string
	Repo ports.OutboxRepository
}

func (p *Publisher) Run(ctx context.Context) { rabbit.Loop(ctx, "outbox", p.run) }
func (p *Publisher) run(ctx context.Context) error {
	conn, ch, e := rabbit.Open(ctx, p.URL)
	if e != nil {
		return e
	}
	defer func() { _ = conn.Close() }()
	defer func() { _ = ch.Close() }()
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	for ctx.Err() == nil {
		if conn.IsClosed() {
			return amqp.ErrClosed
		}
		var publishErr error
		worked, e := p.Repo.Deliver(ctx, func(ctx context.Context, o *ports.Outbox) error {
			call, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			e := rabbit.Publish(call, ch, rabbit.Exchange, string(o.EventType), amqp.Publishing{DeliveryMode: amqp.Persistent, ContentType: "application/json", MessageId: uuid.UUID(o.ID).String(), Type: string(o.EventType), Timestamp: o.CreatedAt, Body: o.Payload}, returns)
			publishErr = e
			if e != nil {
				log.Printf("outbox message=%s type=%s: %v", uuid.UUID(o.ID), o.EventType, e)
			}
			return e
		})
		if e != nil {
			return e
		}
		if publishErr != nil {
			return publishErr
		}
		if !worked {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return ctx.Err()
}

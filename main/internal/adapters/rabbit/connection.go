package rabbit

import (
	"context"
	"fmt"
	amqp "github.com/rabbitmq/amqp091-go"
	"log"
	"net"
	"time"
)

const Exchange = "ticketing.events"

var Queues = map[string][]string{
	"ticketing.payments":      {"booking.pay.request", "booking.refund.request", "event.cancelled"},
	"ticketing.confirmations": {"payment.acquired", "payment.refunded"},
	"ticketing.notifications": {"booking.#", "event.#"},
}

func Open(ctx context.Context, url string) (*amqp.Connection, *amqp.Channel, error) {
	conn, e := amqp.DialConfig(url, amqp.Config{Heartbeat: 10 * time.Second, Dial: func(network, address string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, address)
	}})
	if e != nil {
		return nil, nil, e
	}
	ch, e := conn.Channel()
	if e != nil {
		_ = conn.Close()
		return nil, nil, e
	}
	if e = setup(ch); e != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, e
	}
	if e = ch.Confirm(false); e != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, e
	}
	return conn, ch, nil
}
func setup(ch *amqp.Channel) error {
	if e := ch.ExchangeDeclare(Exchange, "topic", true, false, false, false, nil); e != nil {
		return e
	}
	for name, bindings := range Queues {
		if _, e := ch.QueueDeclare(name+".dead", true, false, false, false, nil); e != nil {
			return e
		}
		if _, e := ch.QueueDeclare(name, true, false, false, false, amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": name + ".dead"}); e != nil {
			return e
		}
		if _, e := ch.QueueDeclare(name+".retry", true, false, false, false, amqp.Table{"x-message-ttl": int32(5000), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": name}); e != nil {
			return e
		}
		for _, key := range bindings {
			if e := ch.QueueBind(name, key, Exchange, false, nil); e != nil {
				return e
			}
		}
	}
	return nil
}
func Publish(ctx context.Context, ch *amqp.Channel, exchange, key string, p amqp.Publishing, returns <-chan amqp.Return) error {
	confirmation, e := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, true, false, p)
	if e != nil {
		return e
	}
	if confirmation == nil {
		return fmt.Errorf("publisher confirms disabled")
	}
	ok, e := confirmation.WaitContext(ctx)
	if e != nil {
		return e
	}
	if !ok {
		return fmt.Errorf("broker rejected publication")
	}
	select {
	case ret := <-returns:
		return fmt.Errorf("unroutable message: %s", ret.ReplyText)
	default:
		return nil
	}
}

// Loop reopens broker connections after failures; DB outbox remains the source of truth.
func Loop(ctx context.Context, name string, run func(context.Context) error) {
	for ctx.Err() == nil {
		if e := run(ctx); e != nil && ctx.Err() == nil {
			log.Printf("%s: %v", name, e)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

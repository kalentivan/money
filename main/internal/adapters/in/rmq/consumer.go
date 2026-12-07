package rmq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/rabbit"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/integration"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"log"
	"time"
)

type Consumer struct {
	URL               string
	Payments          *integration.Payments
	Confirm           *booking.ConfirmPaymentUseCase
	Refund            *booking.ConfirmRefundUseCase
	EventCancellation func(context.Context, uuid.UUID, uuid.UUID) error
	Notify            func(context.Context, uuid.UUID, string, []byte) error
}

func (c *Consumer) Run(ctx context.Context, queue string) {
	rabbit.Loop(ctx, queue, func(ctx context.Context) error { return c.run(ctx, queue) })
}
func (c *Consumer) run(ctx context.Context, queue string) error {
	conn, ch, e := rabbit.Open(ctx, c.URL)
	if e != nil {
		return e
	}
	defer func() { _ = conn.Close() }()
	defer func() { _ = ch.Close() }()
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))
	if e = ch.Qos(1, 0, false); e != nil {
		return e
	}
	deliveries, e := ch.Consume(queue, "", false, false, false, false, nil)
	if e != nil {
		return e
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d, ok := <-deliveries:
			if !ok {
				return amqp.ErrClosed
			}
			id, e := uuid.Parse(d.MessageId)
			action := DeliveryDeadLetter
			if e == nil && id != uuid.Nil {
				call, cancel := context.WithTimeout(ctx, 30*time.Second)
				action, e = c.handle(call, queue, id, d.Type, d.Body)
				cancel()
			}
			if e != nil {
				log.Printf("consumer queue=%s message=%s action=%d: %v", queue, d.MessageId, action, e)
			}
			switch action {
			case DeliveryAck:
				if e = d.Ack(false); e != nil {
					return e
				}
			case DeliveryDeadLetter:
				if e = d.Nack(false, false); e != nil {
					return e
				}
			default:
				call, cancel := context.WithTimeout(ctx, 10*time.Second)
				e = rabbit.Publish(call, ch, "", queue+".retry", amqp.Publishing{DeliveryMode: amqp.Persistent, ContentType: d.ContentType, MessageId: d.MessageId, Type: d.Type, Body: d.Body, Headers: d.Headers}, returns)
				cancel()
				if e != nil {
					return e
				}
				if e = d.Ack(false); e != nil {
					return e
				}
			}
		}
	}
}
func (c *Consumer) handle(ctx context.Context, queue string, id uuid.UUID, typ string, raw []byte) (DeliveryAction, error) {
	if queue == "ticketing.notifications" {
		e := c.Notify(ctx, id, typ, raw)
		return requestAction(e), e
	}
	if queue == "ticketing.payments" {
		if typ == "event.cancelled" {
			var p struct {
				ID uuid.UUID `json:"event_id"`
			}
			if e := json.Unmarshal(raw, &p); e != nil || p.ID == uuid.Nil {
				return DeliveryDeadLetter, fmt.Errorf("invalid event ID")
			}
			e := c.EventCancellation(ctx, p.ID, id)
			return requestAction(e), e
		}
		bid, e := integration.DecodeBooking(raw)
		if e != nil {
			return DeliveryDeadLetter, e
		}
		switch typ {
		case "booking.pay.request":
			e = c.Payments.ProcessPay(ctx, bid, id)
		case "booking.refund.request":
			e = c.Payments.ProcessRefund(ctx, bid, id)
		default:
			return DeliveryDeadLetter, fmt.Errorf("unknown request %s", typ)
		}
		return requestAction(e), e
	}
	var n ports.PaymentNotice
	if e := json.Unmarshal(raw, &n); e != nil || n.BookingID == uuid.Nil {
		return DeliveryDeadLetter, fmt.Errorf("invalid payment confirmation")
	}
	switch typ {
	case "payment.acquired":
		_, _, e := c.Confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: model.BookingID(n.BookingID), MessageID: id})
		return PaymentConfirmationAction(e), e
	case "payment.refunded":
		_, e := c.Refund.Execute(ctx, booking.ConfirmRefundInput{BookingID: model.BookingID(n.BookingID), MessageID: id, Amount: n.Amount, RefundID: n.RefundID})
		return RefundConfirmationAction(e), e
	default:
		return DeliveryDeadLetter, fmt.Errorf("unknown confirmation %s", typ)
	}
}
func requestAction(e error) DeliveryAction {
	if e == nil || errors.Is(e, ports.ErrAlreadyProcessed) {
		return DeliveryAck
	}
	if errors.Is(e, ports.ErrPaymentMismatch) || errors.Is(e, ports.ErrInvalidInboxMessage) {
		return DeliveryDeadLetter
	}
	return DeliveryRequeue
}

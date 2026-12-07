// Package rmq содержит входящий адаптер брокера: consumer'ы событий и политику
// обработки ошибок (ack / requeue / dead letter).
package rmq

import (
	"errors"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// DeliveryAction — решение consumer'а о судьбе доставленного сообщения.
type DeliveryAction int

const (
	// DeliveryAck — подтвердить сообщение: оно обработано или повторять бессмысленно.
	DeliveryAck DeliveryAction = iota
	// DeliveryRequeue — вернуть сообщение в очередь: временный сбой, повтор может помочь.
	DeliveryRequeue
	// DeliveryDeadLetter — отправить в DLQ: повтором не исправить, нужен разбор.
	DeliveryDeadLetter
)

// PaymentConfirmationAction классифицирует ошибку usecase подтверждения оплаты.
//
// nil, ErrAlreadyProcessed и ErrBookingAlreadyPaid — ack: повторная доставка
// не должна создавать билеты. ErrNotFound — requeue: событие об оплате могло
// обогнать коммит брони. ErrBookingNotPayable, ErrTicketCannotBeCreated
// и ErrInvalidInboxMessage — DLQ: состояние требует разбора.
// Остальные ошибки — requeue: временный сбой БД или контекста.
func PaymentConfirmationAction(err error) DeliveryAction {
	switch {
	case err == nil:
		return DeliveryAck
	case errors.Is(err, ports.ErrAlreadyProcessed):
		return DeliveryAck
	case errors.Is(err, model.ErrBookingAlreadyPaid):
		return DeliveryAck
	case errors.Is(err, model.ErrBookingNotPayable):
		return DeliveryDeadLetter
	case errors.Is(err, model.ErrTicketCannotBeCreated):
		return DeliveryDeadLetter
	case errors.Is(err, ports.ErrInvalidInboxMessage):
		return DeliveryDeadLetter
	case errors.Is(err, model.ErrNotFound):
		return DeliveryRequeue
	default:
		return DeliveryRequeue
	}
}

// RefundConfirmationAction классифицирует ошибку usecase подтверждения возврата.
//
// nil, ErrAlreadyProcessed и ErrBookingRefundAlreadyConfirmed — ack:
// повторная доставка не должна применять возврат дважды. ErrNotFound — requeue:
// событие шлюза могло обогнать коммит брони. ErrBookingNotRefundable,
// ErrRefundAmountMismatch, ErrTicketCannotBeRefund и ErrInvalidInboxMessage —
// DLQ: состояние или данные требуют ручного разбора.
// Остальные ошибки — requeue.
func RefundConfirmationAction(err error) DeliveryAction {
	switch {
	case err == nil:
		return DeliveryAck
	case errors.Is(err, ports.ErrAlreadyProcessed):
		return DeliveryAck
	case errors.Is(err, model.ErrBookingRefundAlreadyConfirmed):
		return DeliveryAck
	case errors.Is(err, model.ErrBookingNotRefundable):
		return DeliveryDeadLetter
	case errors.Is(err, model.ErrRefundAmountMismatch):
		return DeliveryDeadLetter
	case errors.Is(err, model.ErrTicketCannotBeRefund):
		return DeliveryDeadLetter
	case errors.Is(err, ports.ErrInvalidInboxMessage):
		return DeliveryDeadLetter
	case errors.Is(err, model.ErrNotFound):
		return DeliveryRequeue
	default:
		return DeliveryRequeue
	}
}

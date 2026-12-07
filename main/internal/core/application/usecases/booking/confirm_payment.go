package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// ConfirmPaymentInput — входные данные сценария подтверждения оплаты.
//
// Сценарий вызывается не из HTTP, а из consumer'а события платёжного сервиса,
// поэтому пользователь и его роль здесь не проверяются.
//
// Now передаётся явно для детерминированности границы холда в тестах.
// Если поле не заполнено, используется текущее время.
//
// MessageID — идентификатор входящего сообщения: по нему событие фиксируется
// в inbox, чтобы повторная доставка не выдала билеты дважды.
type ConfirmPaymentInput struct {
	BookingID model.BookingID
	Now       time.Time
	MessageID uuid.UUID
}

// PayConfirmedPayload — payload outbox-события booking.pay.confirmed.
type PayConfirmedPayload struct {
	BookingID  string              `json:"booking_id"`
	UserID     string              `json:"user_id"`
	EventID    string              `json:"event_id"`
	SeatIDs    []string            `json:"seat_ids"`
	TicketIDs  []string            `json:"ticket_ids"`
	TotalPrice model.Money         `json:"total_price"`
	Status     model.BookingStatus `json:"status"`
	PaidAt     time.Time           `json:"paid_at"`
}

// ConfirmPaymentUseCase применяет факт успешной оплаты к брони.
//
// Usecase ничего не публикует в брокер: смена статуса брони, занятие мест,
// создание билетов и запись outbox-события выполняются одним вызовом
// BookingRepository.SavePaymentResultWithOutbox.
//
// Идемпотентность: сообщение сначала проверяется по inbox, а в транзакции
// репозитория фиксируется повторно — параллельные реплики не выдадут билеты
// дважды. Повторное подтверждение уже оплаченной брони возвращает
// model.ErrBookingAlreadyPaid, consumer подтверждает (ack) такое сообщение
// без повторной выдачи билетов. Гонка двух consumer'ов дополнительно закрывается
// блокировкой строки брони в репозитории и уникальным индексом по месту билета.
type ConfirmPaymentUseCase struct {
	bookingRepo ports.BookingRepository
	inboxRepo   ports.InboxRepository
}

func NewConfirmPaymentUseCase(
	br ports.BookingRepository,
	ir ports.InboxRepository,
) *ConfirmPaymentUseCase {
	return &ConfirmPaymentUseCase{
		bookingRepo: br,
		inboxRepo:   ir,
	}
}

// Execute подтверждает оплату и создаёт по билету на каждое место брони.
//
// Если к моменту подтверждения холд истёк или бронь была отменена, бронь
// переводится в failed, билеты не создаются, а в outbox пишется запрос
// на возврат денег платёжному сервису с соответствующей причиной.
func (uc *ConfirmPaymentUseCase) Execute(
	ctx context.Context,
	in ConfirmPaymentInput,
) (*model.Booking, []*model.Ticket, error) {
	now := uc.normalizeNow(in.Now)
	msg := ports.NewInboxMessage(ports.ConsumerConfirmPayment, in.MessageID)

	if err := ensureEventNotProcessed(ctx, uc.inboxRepo, msg); err != nil {
		return nil, nil, err
	}

	booking, err := uc.bookingRepo.GetByID(ctx, in.BookingID)
	if err != nil {
		return nil, nil, err
	}
	if booking == nil {
		return nil, nil, model.ErrNotFound
	}

	if booking.Status == model.BookingStatusFailed {
		return uc.failPayment(ctx, msg, booking, RefundReasonHoldExpired, now)
	}

	if booking.Status == model.BookingStatusCancelled {
		return uc.failPayment(ctx, msg, booking, RefundReasonCancelledDuringPayment, now)
	}

	if err := ensureBookingPayable(booking); err != nil {
		return nil, nil, err
	}

	if booking.IsExpired(now) {
		return uc.failPayment(ctx, msg, booking, RefundReasonHoldExpired, now)
	}

	if eligibility, ok := uc.bookingRepo.(interface {
		PaymentCanBeApplied(context.Context, model.BookingID, time.Time) (bool, error)
	}); ok {
		allowed, err := eligibility.PaymentCanBeApplied(ctx, booking.ID, now)
		if err != nil {
			return nil, nil, err
		}
		if !allowed {
			return uc.failPayment(ctx, msg, booking, "seats_or_event_unavailable", now)
		}
	}

	if err := booking.Pay(now); err != nil {
		return nil, nil, err
	}

	tickets, err := ticketsForPaidBooking(booking)
	if err != nil {
		return nil, nil, err
	}

	outbox, err := buildBookingPaidOutbox(booking, tickets, now)
	if err != nil {
		return nil, nil, err
	}

	if err := uc.bookingRepo.SavePaymentResultWithOutbox(ctx, msg, booking, tickets, outbox); err != nil {
		return nil, nil, err
	}

	return booking, tickets, nil
}

func (uc *ConfirmPaymentUseCase) normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

// failPayment фиксирует оплату, которую нельзя применить к брони: деньги уже
// списаны, поэтому бронь уходит в failed, а платёжный сервис получает запрос
// на возврат с указанной причиной.
func (uc *ConfirmPaymentUseCase) failPayment(
	ctx context.Context,
	msg ports.InboxMessage,
	booking *model.Booking,
	reason string,
	now time.Time,
) (*model.Booking, []*model.Ticket, error) {
	booking.MarkAsFailed()

	outbox, err := buildBookingRefundRequestOutbox(booking, nil, reason, now)
	if err != nil {
		return nil, nil, err
	}

	if err := uc.bookingRepo.SavePaymentResultWithOutbox(ctx, msg, booking, nil, outbox); err != nil {
		return nil, nil, err
	}

	return booking, nil, nil
}

// ensureBookingPayable отсекает повторную доставку подтверждения и состояния,
// к которым оплату применять нельзя. Отменённая бронь обрабатывается отдельно:
// по ней нужно инициировать возврат, а не ошибку.
func ensureBookingPayable(booking *model.Booking) error {
	switch booking.Status {
	case model.BookingStatusPending:
		return nil
	case model.BookingStatusPaid:
		return fmt.Errorf("%w: повторное подтверждение оплаты", model.ErrBookingAlreadyPaid)
	default:
		return fmt.Errorf("%w: статус %s", model.ErrBookingNotPayable, booking.Status)
	}
}

// ticketsForPaidBooking создаёт по билету на каждое место брони.
// Билеты создаются после Booking.Pay: NewTicket принимает только оплаченную бронь.
func ticketsForPaidBooking(booking *model.Booking) ([]*model.Ticket, error) {
	tickets := make([]*model.Ticket, 0, len(booking.Seats))
	for _, seat := range booking.Seats {
		ticket, err := model.NewTicket(*booking, seat.ID)
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	return tickets, nil
}

func buildBookingPaidOutbox(
	booking *model.Booking,
	tickets []*model.Ticket,
	now time.Time,
) (*ports.Outbox, error) {
	payload, err := json.Marshal(PayConfirmedPayload{
		BookingID:  uuid.UUID(booking.ID).String(),
		UserID:     uuid.UUID(booking.UserID).String(),
		EventID:    uuid.UUID(booking.EventID).String(),
		SeatIDs:    seatIDsToStrings(booking.Seats),
		TicketIDs:  ticketIDsToStrings(tickets),
		TotalPrice: booking.TotalPrice,
		Status:     booking.Status,
		PaidAt:     now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.pay.confirmed: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingPayConfirmed, payload, now), nil
}

func ticketIDsToStrings(tickets []*model.Ticket) []string {
	ids := make([]string, len(tickets))
	for i, ticket := range tickets {
		ids[i] = uuid.UUID(ticket.ID).String()
	}
	return ids
}

package booking

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// ConfirmRefundInput — входные данные сценария подтверждения возврата денег.
//
// Сценарий вызывается не из HTTP, а из consumer'а события платёжного шлюза,
// поэтому пользователь и его роль здесь не проверяются.
//
// MessageID — идентификатор входящего сообщения: по нему событие фиксируется
// в inbox, чтобы повторная доставка не применила возврат дважды.
// RefundedAt — время возврата из события шлюза; если не заполнено,
// используется текущее время для детерминированных тестов.
type ConfirmRefundInput struct {
	BookingID  model.BookingID
	RefundID   string
	Amount     model.Money
	RefundedAt time.Time
	MessageID  uuid.UUID
}

// ConfirmRefundUseCase применяет подтверждённый шлюзом возврат денег.
//
// Только здесь меняются статусы: бронь → refunded, билеты → refunded,
// места → free. Запрос возврата (RefundUseCase) ничего не меняет.
//
// Идемпотентность: повторная доставка отсекается inbox, а повторное
// подтверждение уже возвращённой брони возвращает
// model.ErrBookingRefundAlreadyConfirmed — consumer подтверждает (ack)
// такое сообщение без повторного возврата.
type ConfirmRefundUseCase struct {
	bookingRepo ports.BookingRepository
	inboxRepo   ports.InboxRepository
}

func NewConfirmRefundUseCase(
	br ports.BookingRepository,
	ir ports.InboxRepository,
) *ConfirmRefundUseCase {
	return &ConfirmRefundUseCase{
		bookingRepo: br,
		inboxRepo:   ir,
	}
}

// Execute применяет возврат: бронь и билеты → refunded, места освобождаются.
func (uc *ConfirmRefundUseCase) Execute(
	ctx context.Context,
	in ConfirmRefundInput,
) (*model.Booking, error) {
	refundedAt := uc.normalizeRefundedAt(in.RefundedAt)
	msg := ports.NewInboxMessage(ports.ConsumerConfirmRefund, in.MessageID)

	if err := ensureEventNotProcessed(ctx, uc.inboxRepo, msg); err != nil {
		return nil, err
	}

	booking, err := uc.loadBooking(ctx, in.BookingID)
	if err != nil {
		return nil, err
	}

	if err := ensureRefundConfirmable(booking, in.Amount); err != nil {
		return nil, err
	}

	tickets, err := uc.loadRefundTickets(ctx, booking)
	if err != nil {
		return nil, err
	}

	if err := markTicketsRefunded(tickets); err != nil {
		return nil, err
	}

	if err := booking.ConfirmRefund(); err != nil {
		return nil, err
	}

	outbox, err := buildBookingRefundConfirmedOutbox(booking, in.RefundID, refundedAt)
	if err != nil {
		return nil, err
	}

	if err := uc.bookingRepo.ConfirmRefundWithOutbox(ctx, msg, booking, tickets, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

func (uc *ConfirmRefundUseCase) normalizeRefundedAt(refundedAt time.Time) time.Time {
	if refundedAt.IsZero() {
		return time.Now()
	}
	return refundedAt
}

func (uc *ConfirmRefundUseCase) loadBooking(
	ctx context.Context,
	id model.BookingID,
) (*model.Booking, error) {
	booking, err := uc.bookingRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if booking == nil {
		return nil, model.ErrNotFound
	}
	return booking, nil
}

// loadRefundTickets загружает билеты брони и сверяет их количество с местами.
// Для брони из failed (оплата пришла после истечения холда) билетов нет.
func (uc *ConfirmRefundUseCase) loadRefundTickets(
	ctx context.Context,
	booking *model.Booking,
) ([]*model.Ticket, error) {
	tickets, err := uc.bookingRepo.GetTicketsByBookingID(ctx, booking.ID)
	if err != nil {
		return nil, err
	}
	if booking.Status == model.BookingStatusPaid && len(tickets) != len(booking.Seats) {
		return nil, fmt.Errorf(
			"%w: билетов %d, мест %d",
			model.ErrBookingNotRefundable, len(tickets), len(booking.Seats),
		)
	}
	return tickets, nil
}

func ensureRefundConfirmable(booking *model.Booking, amount model.Money) error {
	switch booking.Status {
	case model.BookingStatusRefunded:
		return fmt.Errorf("%w: статус %s", model.ErrBookingRefundAlreadyConfirmed, booking.Status)
	case model.BookingStatusPaid, model.BookingStatusFailed:
	default:
		return fmt.Errorf("%w: статус %s", model.ErrBookingNotRefundable, booking.Status)
	}

	if amount != booking.TotalPrice {
		return fmt.Errorf(
			"%w: возврат %d, сумма брони %d",
			model.ErrRefundAmountMismatch, amount, booking.TotalPrice,
		)
	}
	return nil
}

func markTicketsRefunded(tickets []*model.Ticket) error {
	for _, ticket := range tickets {
		if err := ticket.MarkRefunded(); err != nil {
			return fmt.Errorf("возврат билета %s: %w", uuid.UUID(ticket.ID).String(), err)
		}
	}
	return nil
}

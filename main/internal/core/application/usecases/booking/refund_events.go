package booking

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// Причины запроса возврата денег. Позволяют потребителю отличить возврат
// по инициативе клиента, возврат из-за истёкшего холда и возврат из-за отмены
// брони, пока шла оплата.
const (
	RefundReasonHoldExpired            = "hold_expired"
	RefundReasonClient                 = "client_refund"
	RefundReasonCancelledDuringPayment = "cancelled_during_payment"
)

// RefundPayload — payload outbox-события booking.refund.request.
//
// Событие означает «по брони нужно вернуть деньги», а не «деньги уже вернулись»:
// статусы брони и билетов на этом этапе не меняются. Факт возврата подтверждает
// платёжный шлюз событием booking.refunded.
type RefundPayload struct {
	BookingID      string              `json:"booking_id"`
	UserID         string              `json:"user_id"`
	EventID        string              `json:"event_id"`
	SeatIDs        []string            `json:"seat_ids"`
	TicketIDs      []string            `json:"ticket_ids"`
	Amount         model.Money         `json:"amount"`
	Status         model.BookingStatus `json:"status"`
	Reason         string              `json:"reason"`
	IdempotencyKey string              `json:"idempotency_key"`
	RequestedAt    time.Time           `json:"requested_at"`
}

// RefundConfirmedPayload — payload outbox-события booking.refund.confirmed.
// Событие уходит в сервис уведомлений после того, как шлюз подтвердил возврат денег.
type RefundConfirmedPayload struct {
	BookingID  string      `json:"booking_id"`
	UserID     string      `json:"user_id"`
	Amount     model.Money `json:"amount"`
	RefundID   string      `json:"refund_id"`
	RefundedAt time.Time   `json:"refunded_at"`
}

// buildBookingRefundRequestOutbox собирает запрос возврата денег.
// tickets может быть пустым: при истёкшем холде билеты не создавались.
func buildBookingRefundRequestOutbox(
	booking *model.Booking,
	tickets []*model.Ticket,
	reason string,
	now time.Time,
) (*ports.Outbox, error) {
	bookingID := uuid.UUID(booking.ID).String()

	payload, err := json.Marshal(RefundPayload{
		BookingID:      bookingID,
		UserID:         uuid.UUID(booking.UserID).String(),
		EventID:        uuid.UUID(booking.EventID).String(),
		SeatIDs:        seatIDsToStrings(booking.Seats),
		TicketIDs:      ticketIDsToStrings(tickets),
		Amount:         booking.TotalPrice,
		Status:         booking.Status,
		Reason:         reason,
		IdempotencyKey: bookingID,
		RequestedAt:    now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.refund.request: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingRefundRequest, payload, now), nil
}

// buildBookingRefundConfirmedOutbox собирает событие о подтверждённом возврате денег.
func buildBookingRefundConfirmedOutbox(
	booking *model.Booking,
	refundID string,
	refundedAt time.Time,
) (*ports.Outbox, error) {
	payload, err := json.Marshal(RefundConfirmedPayload{
		BookingID:  uuid.UUID(booking.ID).String(),
		UserID:     uuid.UUID(booking.UserID).String(),
		Amount:     booking.TotalPrice,
		RefundID:   refundID,
		RefundedAt: refundedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.refund.confirmed: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingRefundConfirmed, payload, refundedAt), nil
}

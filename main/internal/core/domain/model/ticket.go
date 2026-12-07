package model

import (
	"errors"
	"fmt"
	"github.com/google/uuid"
	"time"
)

var (
	ErrTicketAlreadyUsed     = errors.New("билет уже использован")
	ErrTicketCannotBeRefund  = errors.New("билет нельзя вернуть")
	ErrTicketCannotBeUsed    = errors.New("билет нельзя использовать")
	ErrTicketCannotBeCreated = errors.New("билет не может быть создан")
)

type TicketID uuid.UUID

func NewTicketID() TicketID { return TicketID(uuid.New()) }

type TicketStatus string

const (
	TicketStatusValid    TicketStatus = "valid"    // Билет годный
	TicketStatusUsed     TicketStatus = "used"     // Билет использован
	TicketStatusRefunded TicketStatus = "refunded" // Билет возвращён
)

type Ticket struct {
	Code   string
	ID     TicketID
	SeatID SeatID
	Status TicketStatus
}

func NewTicket(booking Booking, seatID SeatID) (*Ticket, error) {
	if booking.Status != BookingStatusPaid {
		return nil, fmt.Errorf("%w: booking not paid", ErrTicketCannotBeCreated)
	}
	isValidSeat := false
	for _, seat := range booking.Seats {
		if seat.ID == seatID {
			isValidSeat = true
		}
	}
	if !isValidSeat {
		return nil, fmt.Errorf("%w: seat not from booking", ErrTicketCannotBeCreated)
	}
	return &Ticket{
		ID:     NewTicketID(),
		SeatID: seatID,
		Status: TicketStatusValid,
	}, nil
}

func (t *Ticket) Use() error {
	if t.Status != TicketStatusValid {
		return fmt.Errorf("%w: ticket already used or refund", ErrTicketCannotBeUsed)
	}
	t.Status = TicketStatusUsed
	return nil
}

// CanRefund проверяет, можно ли вернуть билет на момент now.
//
// Возврат запрещён для использованного и уже возвращённого билета,
// а также позже чем за час до начала мероприятия. Проверка нужна на этапе
// запроса возврата; подтверждение от шлюза может прийти позже и использует
// только MarkRefunded, чтобы не отклонить возврат, запрошенный вовремя.
func (t *Ticket) CanRefund(now, eventStart time.Time) error {
	if t.Status == TicketStatusUsed {
		return fmt.Errorf("%w: ticket already used", ErrTicketCannotBeRefund)
	}
	if t.Status == TicketStatusRefunded {
		return fmt.Errorf("%w: ticket already refund", ErrTicketCannotBeRefund)
	}
	if !now.Before(eventStart.Add(-time.Hour)) {
		return fmt.Errorf("%w: too late for refund", ErrTicketCannotBeRefund)
	}
	return nil
}

// MarkRefunded переводит годный билет в возвращённый.
// Вызывается только после подтверждения возврата денег платёжным шлюзом.
func (t *Ticket) MarkRefunded() error {
	if t.Status != TicketStatusValid {
		return fmt.Errorf("%w: ticket status %s", ErrTicketCannotBeRefund, t.Status)
	}
	t.Status = TicketStatusRefunded
	return nil
}

// Refund проверяет возможность возврата и сразу помечает билет возвращённым.
func (t *Ticket) Refund(now, eventStart time.Time) error {
	if err := t.CanRefund(now, eventStart); err != nil {
		return err
	}
	return t.MarkRefunded()
}

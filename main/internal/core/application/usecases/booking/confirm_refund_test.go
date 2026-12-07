package booking

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func TestConfirmBookingRefund_Execute_SuccessPaidRefund(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	refundedAt := now.Add(2 * time.Minute)
	userID := model.NewUserID()
	booking := makePaidTestBooking(userID, now)
	tickets := makeValidTickets(booking)

	bookingRepo := &refundFakeBookingRepo{booking: booking, tickets: tickets}
	inbox := &confirmFakeInboxRepo{}
	uc := NewConfirmRefundUseCase(bookingRepo, inbox)

	msgID := uuid.New()
	refundID := "refund-1"

	got, err := uc.Execute(context.Background(), ConfirmRefundInput{
		BookingID:  booking.ID,
		RefundID:   refundID,
		Amount:     booking.TotalPrice,
		RefundedAt: refundedAt,
		MessageID:  msgID,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != booking {
		t.Fatal("expected the same booking instance")
	}
	if booking.Status != model.BookingStatusRefunded {
		t.Fatalf("booking must be refunded, got %s", booking.Status)
	}
	for _, ticket := range tickets {
		if ticket.Status != model.TicketStatusRefunded {
			t.Fatalf("ticket must be refunded, got %s", ticket.Status)
		}
	}
	if bookingRepo.confirmCalls != 1 {
		t.Fatalf("expected 1 confirm call, got %d", bookingRepo.confirmCalls)
	}
	if bookingRepo.savedTickets == nil {
		t.Fatal("repository did not receive tickets")
	}
	if bookingRepo.gotMsg != ports.NewInboxMessage(ports.ConsumerConfirmRefund, msgID) {
		t.Fatalf("unexpected inbox message: %+v", bookingRepo.gotMsg)
	}

	outbox := bookingRepo.confirmOutbox
	if outbox == nil {
		t.Fatal("expected outbox event")
	}
	if outbox.EventType != ports.OutboxBookingRefundConfirmed {
		t.Fatalf("unexpected outbox type: %s", outbox.EventType)
	}

	var payload RefundConfirmedPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected booking_id: %s", payload.BookingID)
	}
	if payload.UserID != uuid.UUID(userID).String() {
		t.Fatalf("unexpected user_id: %s", payload.UserID)
	}
	if payload.Amount != booking.TotalPrice {
		t.Fatalf("unexpected amount: %d", payload.Amount)
	}
	if payload.RefundID != refundID {
		t.Fatalf("unexpected refund_id: %s", payload.RefundID)
	}
	if !payload.RefundedAt.Equal(refundedAt) {
		t.Fatalf("unexpected refunded_at: %v", payload.RefundedAt)
	}
}

func TestConfirmBookingRefund_Execute_SuccessExpiredHold(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	booking := makePaidTestBooking(model.NewUserID(), now)
	booking.Status = model.BookingStatusFailed

	bookingRepo := &refundFakeBookingRepo{booking: booking}
	// При истёкшем холде билеты не создавались.
	uc := NewConfirmRefundUseCase(bookingRepo, &confirmFakeInboxRepo{})

	got, err := uc.Execute(context.Background(), ConfirmRefundInput{
		BookingID: booking.ID,
		RefundID:  "refund-2",
		Amount:    booking.TotalPrice,
		MessageID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Status != model.BookingStatusRefunded {
		t.Fatalf("booking must be refunded, got %s", got.Status)
	}
	if bookingRepo.confirmCalls != 1 {
		t.Fatalf("expected 1 confirm call, got %d", bookingRepo.confirmCalls)
	}
}

func TestConfirmBookingRefund_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()

	paidBooking := func() *model.Booking {
		return makePaidTestBooking(userID, now)
	}

	tests := []struct {
		name             string
		booking          *model.Booking
		tickets          func(*model.Booking) []*model.Ticket
		amount           model.Money
		bookingErr       error
		ticketsErr       error
		confirmErr       error
		inboxProcessed   bool
		inboxErr         error
		emptyMessage     bool
		wantErr          error
		wantGetCalls     int
		wantConfirmCalls int
	}{
		{
			name:             "бронь не найдена",
			wantErr:          model.ErrNotFound,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name: "возврат уже подтверждён",
			booking: func() *model.Booking {
				b := paidBooking()
				b.Status = model.BookingStatusRefunded
				return b
			}(),
			wantErr:          model.ErrBookingRefundAlreadyConfirmed,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name: "неоплаченную бронь подтвердить нельзя",
			booking: func() *model.Booking {
				b := paidBooking()
				b.Status = model.BookingStatusPending
				return b
			}(),
			wantErr:          model.ErrBookingNotRefundable,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name: "отменённую бронь подтвердить нельзя",
			booking: func() *model.Booking {
				b := paidBooking()
				b.Status = model.BookingStatusCancelled
				return b
			}(),
			wantErr:          model.ErrBookingNotRefundable,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name:             "сумма возврата не совпадает",
			booking:          paidBooking(),
			amount:           100,
			wantErr:          model.ErrRefundAmountMismatch,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name:    "использованный билет вернуть нельзя",
			booking: paidBooking(),
			tickets: func(b *model.Booking) []*model.Ticket {
				tickets := makeValidTickets(b)
				tickets[0].Status = model.TicketStatusUsed
				return tickets
			},
			wantErr:          model.ErrTicketCannotBeRefund,
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name:             "ошибка загрузки билетов",
			booking:          paidBooking(),
			ticketsErr:       errors.New("db error"),
			wantErr:          errors.New("db error"),
			wantGetCalls:     1,
			wantConfirmCalls: 0,
		},
		{
			name:             "событие уже обработано",
			booking:          paidBooking(),
			inboxProcessed:   true,
			wantErr:          ports.ErrAlreadyProcessed,
			wantGetCalls:     0,
			wantConfirmCalls: 0,
		},
		{
			name:             "ошибка чтения inbox",
			booking:          paidBooking(),
			inboxErr:         errors.New("db error"),
			wantErr:          errors.New("db error"),
			wantGetCalls:     0,
			wantConfirmCalls: 0,
		},
		{
			name:             "не передан message_id",
			booking:          paidBooking(),
			emptyMessage:     true,
			wantErr:          ports.ErrInvalidInboxMessage,
			wantGetCalls:     0,
			wantConfirmCalls: 0,
		},
		{
			name:             "ошибка сохранения результата",
			booking:          paidBooking(),
			confirmErr:       errors.New("db error"),
			wantErr:          errors.New("db error"),
			wantGetCalls:     1,
			wantConfirmCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			booking := tc.booking

			var tickets []*model.Ticket
			if booking != nil {
				if tc.tickets != nil {
					tickets = tc.tickets(booking)
				} else {
					tickets = makeValidTickets(booking)
				}
			}

			bookingRepo := &refundFakeBookingRepo{
				booking:    booking,
				getErr:     tc.bookingErr,
				tickets:    tickets,
				ticketsErr: tc.ticketsErr,
				confirmErr: tc.confirmErr,
			}
			inbox := &confirmFakeInboxRepo{processed: tc.inboxProcessed, err: tc.inboxErr}
			uc := NewConfirmRefundUseCase(bookingRepo, inbox)

			amount := model.Money(0)
			if booking != nil {
				amount = booking.TotalPrice
			}
			if tc.amount != 0 {
				amount = tc.amount
			}

			msgID := uuid.New()
			if tc.emptyMessage {
				msgID = uuid.Nil
			}

			bookingID := model.NewBookingID()
			if booking != nil {
				bookingID = booking.ID
			}

			got, err := uc.Execute(context.Background(), ConfirmRefundInput{
				BookingID:  bookingID,
				RefundID:   "refund-3",
				Amount:     amount,
				RefundedAt: now,
				MessageID:  msgID,
			})

			if got != nil {
				t.Fatal("expected nil booking on error")
			}
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if err == nil {
				t.Fatalf("expected error %v, got nil", tc.wantErr)
			} else if !errors.Is(err, tc.wantErr) && err.Error() != tc.wantErr.Error() {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}

			if bookingRepo.getCalls != tc.wantGetCalls {
				t.Fatalf("expected %d GetByID calls, got %d", tc.wantGetCalls, bookingRepo.getCalls)
			}
			if bookingRepo.confirmCalls != tc.wantConfirmCalls {
				t.Fatalf("expected %d ConfirmRefundWithOutbox calls, got %d", tc.wantConfirmCalls, bookingRepo.confirmCalls)
			}
			if tc.wantConfirmCalls == 0 && bookingRepo.confirmOutbox != nil {
				t.Fatal("outbox must not be created on validation failure")
			}
		})
	}
}

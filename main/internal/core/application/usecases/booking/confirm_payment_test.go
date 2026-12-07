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

type confirmFakeBookingRepo struct {
	booking *model.Booking
	getErr  error
	saveErr error

	getCalls  int
	saveCalls int
	saved     *model.Booking
	tickets   []*model.Ticket
	outbox    *ports.Outbox
	msg       ports.InboxMessage
}

func (f *confirmFakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.booking != nil && f.booking.ID != id {
		return nil, nil
	}
	return f.booking, nil
}

func (f *confirmFakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) UpdateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) SavePaymentResultWithOutbox(
	_ context.Context,
	msg ports.InboxMessage,
	booking *model.Booking,
	tickets []*model.Ticket,
	event *ports.Outbox,
) error {
	f.saveCalls++
	if f.saveErr != nil {
		return f.saveErr
	}
	f.msg = msg
	f.saved = booking
	f.tickets = tickets
	f.outbox = event
	return nil
}

func (f *confirmFakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *confirmFakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

type confirmFakeInboxRepo struct {
	processed bool
	err       error
	calls     int
	gotMsg    ports.InboxMessage
}

func (f *confirmFakeInboxRepo) IsProcessed(_ context.Context, msg ports.InboxMessage) (bool, error) {
	f.calls++
	f.gotMsg = msg
	return f.processed, f.err
}

func makeConfirmTestBooking(userID model.UserID, now time.Time) *model.Booking {
	eventID := model.NewEventID()
	return &model.Booking{
		ID:      model.NewBookingID(),
		UserID:  userID,
		EventID: eventID,
		Seats: []model.Seat{
			{ID: model.NewSeatID(), EventID: eventID, Price: 1000, Status: model.SeatStatusBooked},
			{ID: model.NewSeatID(), EventID: eventID, Price: 1500, Status: model.SeatStatusBooked},
		},
		Status:     model.BookingStatusPending,
		TotalPrice: 2500,
		ExpiresAt:  now.Add(10 * time.Minute),
		CreatedAt:  now.Add(-time.Minute),
	}
}

func TestConfirmBookingPayment_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	booking := makeConfirmTestBooking(model.NewUserID(), now)

	repo := &confirmFakeBookingRepo{booking: booking}
	inbox := &confirmFakeInboxRepo{}
	uc := NewConfirmPaymentUseCase(repo, inbox)
	msgID := uuid.New()

	gotBooking, gotTickets, err := uc.Execute(context.Background(), ConfirmPaymentInput{
		BookingID: booking.ID,
		Now:       now,
		MessageID: msgID,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inbox.calls != 1 {
		t.Fatalf("expected 1 inbox check, got %d", inbox.calls)
	}
	if inbox.gotMsg != ports.NewInboxMessage(ports.ConsumerConfirmPayment, msgID) {
		t.Fatalf("unexpected inbox message: %+v", inbox.gotMsg)
	}
	if repo.msg != inbox.gotMsg {
		t.Fatalf("repository must receive the same inbox message: %+v", repo.msg)
	}
	if gotBooking != booking {
		t.Fatal("expected the same booking instance")
	}
	if gotBooking.Status != model.BookingStatusPaid {
		t.Fatalf("booking must be paid, got %s", gotBooking.Status)
	}
	if repo.saveCalls != 1 {
		t.Fatalf("expected 1 save call, got %d", repo.saveCalls)
	}
	if repo.saved != booking {
		t.Fatal("repository did not receive the booking")
	}
	if len(gotTickets) != len(booking.Seats) {
		t.Fatalf("expected %d tickets, got %d", len(booking.Seats), len(gotTickets))
	}

	seenTicketIDs := make(map[model.TicketID]struct{}, len(gotTickets))
	for i, ticket := range gotTickets {
		if ticket.Status != model.TicketStatusValid {
			t.Fatalf("ticket %d must be valid, got %s", i, ticket.Status)
		}
		if ticket.SeatID != booking.Seats[i].ID {
			t.Fatalf("ticket %d references seat %s, want %s", i, ticket.SeatID, booking.Seats[i].ID)
		}
		if _, ok := seenTicketIDs[ticket.ID]; ok {
			t.Fatalf("ticket id %s is not unique", ticket.ID)
		}
		seenTicketIDs[ticket.ID] = struct{}{}
	}

	if repo.outbox == nil {
		t.Fatal("expected outbox event")
	}
	if repo.outbox.EventType != ports.OutboxBookingPayConfirmed {
		t.Fatalf("unexpected outbox type: %s", repo.outbox.EventType)
	}
	if !repo.outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", repo.outbox.CreatedAt)
	}

	var payload PayConfirmedPayload
	if err := json.Unmarshal(repo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected booking_id: %s", payload.BookingID)
	}
	if payload.UserID != uuid.UUID(booking.UserID).String() {
		t.Fatalf("unexpected user_id: %s", payload.UserID)
	}
	if payload.EventID != uuid.UUID(booking.EventID).String() {
		t.Fatalf("unexpected event_id: %s", payload.EventID)
	}
	if payload.Status != model.BookingStatusPaid {
		t.Fatalf("unexpected status: %s", payload.Status)
	}
	if payload.TotalPrice != booking.TotalPrice {
		t.Fatalf("unexpected total_price: %d", payload.TotalPrice)
	}
	if !payload.PaidAt.Equal(now) {
		t.Fatalf("unexpected paid_at: %v", payload.PaidAt)
	}
	if len(payload.SeatIDs) != len(booking.Seats) {
		t.Fatalf("unexpected seat_ids: %+v", payload.SeatIDs)
	}
	if len(payload.TicketIDs) != len(gotTickets) {
		t.Fatalf("unexpected ticket_ids: %+v", payload.TicketIDs)
	}
	for i, ticket := range gotTickets {
		if payload.TicketIDs[i] != uuid.UUID(ticket.ID).String() {
			t.Fatalf("unexpected ticket_ids[%d]: %s", i, payload.TicketIDs[i])
		}
	}
}

func TestConfirmBookingPayment_Execute_RepeatDelivery(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	booking := makeConfirmTestBooking(model.NewUserID(), now)

	repo := &confirmFakeBookingRepo{booking: booking}
	inbox := &confirmFakeInboxRepo{}
	uc := NewConfirmPaymentUseCase(repo, inbox)
	msgID := uuid.New()

	if _, _, err := uc.Execute(context.Background(), ConfirmPaymentInput{
		BookingID: booking.ID,
		Now:       now,
		MessageID: msgID,
	}); err != nil {
		t.Fatalf("unexpected error on first delivery: %v", err)
	}

	tickets, _, err := uc.Execute(context.Background(), ConfirmPaymentInput{
		BookingID: booking.ID,
		Now:       now,
		MessageID: msgID,
	})
	if !errors.Is(err, model.ErrBookingAlreadyPaid) {
		t.Fatalf("expected ErrBookingAlreadyPaid, got %v", err)
	}
	if tickets != nil {
		t.Fatal("repeat delivery must not create tickets")
	}
	if repo.saveCalls != 1 {
		t.Fatalf("repeat delivery must not save again, got %d calls", repo.saveCalls)
	}
}

func TestConfirmBookingPayment_Execute_ExpiredHoldRequestsRefund(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	booking := makeConfirmTestBooking(model.NewUserID(), now)
	booking.ExpiresAt = now // момент ExpiresAt уже считается истёкшим

	repo := &confirmFakeBookingRepo{booking: booking}
	inbox := &confirmFakeInboxRepo{}
	uc := NewConfirmPaymentUseCase(repo, inbox)

	gotBooking, gotTickets, err := uc.Execute(context.Background(), ConfirmPaymentInput{
		BookingID: booking.ID,
		Now:       now,
		MessageID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotBooking.Status != model.BookingStatusFailed {
		t.Fatalf("booking must be failed, got %s", gotBooking.Status)
	}
	if gotTickets != nil {
		t.Fatal("expired hold must not produce tickets")
	}
	if repo.saveCalls != 1 {
		t.Fatalf("expected 1 save call, got %d", repo.saveCalls)
	}
	if repo.outbox == nil || repo.outbox.EventType != ports.OutboxBookingRefundRequest {
		t.Fatalf("expected refund request outbox, got %+v", repo.outbox)
	}

	var payload RefundPayload
	if err := json.Unmarshal(repo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected booking_id: %s", payload.BookingID)
	}
	if payload.Reason != RefundReasonHoldExpired {
		t.Fatalf("unexpected reason: %s", payload.Reason)
	}
	if payload.Amount != booking.TotalPrice {
		t.Fatalf("unexpected amount: %d", payload.Amount)
	}
	if payload.IdempotencyKey != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected idempotency_key: %s", payload.IdempotencyKey)
	}
	if len(payload.TicketIDs) != 0 {
		t.Fatalf("expired hold must not reference tickets, got %+v", payload.TicketIDs)
	}
}

func TestConfirmBookingPayment_Execute_CancelledDuringPaymentRequestsRefund(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	booking := makeConfirmTestBooking(model.NewUserID(), now)
	booking.Status = model.BookingStatusCancelled

	repo := &confirmFakeBookingRepo{booking: booking}
	inbox := &confirmFakeInboxRepo{}
	uc := NewConfirmPaymentUseCase(repo, inbox)

	gotBooking, gotTickets, err := uc.Execute(context.Background(), ConfirmPaymentInput{
		BookingID: booking.ID,
		Now:       now,
		MessageID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotBooking.Status != model.BookingStatusFailed {
		t.Fatalf("booking must be failed, got %s", gotBooking.Status)
	}
	if gotTickets != nil {
		t.Fatal("cancelled booking must not produce tickets")
	}
	if repo.saveCalls != 1 {
		t.Fatalf("expected 1 save call, got %d", repo.saveCalls)
	}
	if repo.outbox == nil || repo.outbox.EventType != ports.OutboxBookingRefundRequest {
		t.Fatalf("expected refund request outbox, got %+v", repo.outbox)
	}

	var payload RefundPayload
	if err := json.Unmarshal(repo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected booking_id: %s", payload.BookingID)
	}
	if payload.Reason != RefundReasonCancelledDuringPayment {
		t.Fatalf("unexpected reason: %s", payload.Reason)
	}
	if payload.Amount != booking.TotalPrice {
		t.Fatalf("unexpected amount: %d", payload.Amount)
	}
	if payload.IdempotencyKey != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected idempotency_key: %s", payload.IdempotencyKey)
	}
	if len(payload.TicketIDs) != 0 {
		t.Fatalf("cancelled booking must not reference tickets, got %+v", payload.TicketIDs)
	}
}

func TestConfirmBookingPayment_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		booking        *model.Booking
		getErr         error
		saveErr        error
		inboxProcessed bool
		inboxErr       error
		emptyMessage   bool
		wantErr        error
		wantGetCalls   int
		wantSaveCalls  int
	}{
		{
			name:          "бронь не найдена",
			wantErr:       model.ErrNotFound,
			wantGetCalls:  1,
			wantSaveCalls: 0,
		},
		{
			name:           "событие уже обработано",
			booking:        makeConfirmTestBooking(model.NewUserID(), now),
			inboxProcessed: true,
			wantErr:        ports.ErrAlreadyProcessed,
			wantGetCalls:   0,
			wantSaveCalls:  0,
		},
		{
			name:          "ошибка чтения inbox",
			booking:       makeConfirmTestBooking(model.NewUserID(), now),
			inboxErr:      errors.New("db error"),
			wantErr:       errors.New("db error"),
			wantGetCalls:  0,
			wantSaveCalls: 0,
		},
		{
			name:          "не передан message_id",
			booking:       makeConfirmTestBooking(model.NewUserID(), now),
			emptyMessage:  true,
			wantErr:       ports.ErrInvalidInboxMessage,
			wantGetCalls:  0,
			wantSaveCalls: 0,
		},
		{
			name:          "ошибка загрузки брони",
			getErr:        errors.New("db error"),
			wantErr:       errors.New("db error"),
			wantGetCalls:  1,
			wantSaveCalls: 0,
		},
		{
			name: "бронь уже оплачена",
			booking: func() *model.Booking {
				b := makeConfirmTestBooking(model.NewUserID(), now)
				b.Status = model.BookingStatusPaid
				return b
			}(),
			wantErr:       model.ErrBookingAlreadyPaid,
			wantGetCalls:  1,
			wantSaveCalls: 0,
		},
		{
			name: "refunded бронь нельзя оплатить",
			booking: func() *model.Booking {
				b := makeConfirmTestBooking(model.NewUserID(), now)
				b.Status = model.BookingStatusRefunded
				return b
			}(),
			wantErr:       model.ErrBookingNotPayable,
			wantGetCalls:  1,
			wantSaveCalls: 0,
		},
		{
			name:          "ошибка репозитория при сохранении",
			booking:       makeConfirmTestBooking(model.NewUserID(), now),
			saveErr:       errors.New("db error"),
			wantErr:       errors.New("db error"),
			wantGetCalls:  1,
			wantSaveCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &confirmFakeBookingRepo{
				booking: tc.booking,
				getErr:  tc.getErr,
				saveErr: tc.saveErr,
			}
			inbox := &confirmFakeInboxRepo{
				processed: tc.inboxProcessed,
				err:       tc.inboxErr,
			}
			uc := NewConfirmPaymentUseCase(repo, inbox)

			bookingID := model.NewBookingID()
			if tc.booking != nil {
				bookingID = tc.booking.ID
			}

			msgID := uuid.New()
			if tc.emptyMessage {
				msgID = uuid.Nil
			}

			gotBooking, gotTickets, err := uc.Execute(context.Background(), ConfirmPaymentInput{
				BookingID: bookingID,
				Now:       now,
				MessageID: msgID,
			})

			if gotBooking != nil || gotTickets != nil {
				t.Fatal("expected nil booking and tickets on error")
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

			if repo.getCalls != tc.wantGetCalls {
				t.Fatalf("expected %d GetByID calls, got %d", tc.wantGetCalls, repo.getCalls)
			}
			if repo.saveCalls != tc.wantSaveCalls {
				t.Fatalf("expected %d SavePaymentResultWithOutbox calls, got %d", tc.wantSaveCalls, repo.saveCalls)
			}
			if tc.wantSaveCalls == 0 && repo.outbox != nil {
				t.Fatal("outbox must not be created on validation failure")
			}
		})
	}
}

func TestConfirmPayment_ExpiredWorkerAlreadyFailedBooking(t *testing.T) {
	now := time.Now()
	b := makeConfirmTestBooking(model.NewUserID(), now)
	b.Status = model.BookingStatusFailed
	repo := &confirmFakeBookingRepo{booking: b}
	uc := NewConfirmPaymentUseCase(repo, &confirmFakeInboxRepo{})
	got, tickets, err := uc.Execute(context.Background(), ConfirmPaymentInput{BookingID: b.ID, MessageID: uuid.New(), Now: now})
	if err != nil || got.Status != model.BookingStatusFailed || len(tickets) != 0 || repo.outbox.EventType != ports.OutboxBookingRefundRequest {
		t.Fatalf("late payment must schedule compensation: booking=%v tickets=%v err=%v", got, tickets, err)
	}
}

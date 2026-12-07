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

type payFakeUserRepo struct {
	user  *model.User
	err   error
	calls int
}

func (f *payFakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

type payFakeBookingRepo struct {
	booking   *model.Booking
	getErr    error
	updateErr error

	getCalls    int
	updateCalls int
	updated     *model.Booking
	outbox      *ports.Outbox
	outboxes    []*ports.Outbox
}

func (f *payFakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *payFakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errors.New("not implemented")
}

func (f *payFakeBookingRepo) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.booking != nil && f.booking.ID != id {
		return nil, nil
	}
	return f.booking, nil
}

func (f *payFakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *payFakeBookingRepo) UpdateWithOutbox(_ context.Context, booking *model.Booking, event *ports.Outbox) error {
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updated = booking
	f.outbox = event
	f.outboxes = append(f.outboxes, event)
	return nil
}

func (f *payFakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *payFakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *payFakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errors.New("not implemented")
}

func (f *payFakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *payFakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *payFakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *payFakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func makePayTestBooking(userID model.UserID, now time.Time) *model.Booking {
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

func TestPayBooking_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePayTestBooking(userID, now)

	userRepo := &payFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &payFakeBookingRepo{booking: booking}
	uc := NewPayUseCase(bookingRepo, userRepo)

	got, err := uc.Execute(context.Background(), PayInput{
		UserID:    userID,
		BookingID: booking.ID,
		Now:       now,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != booking {
		t.Fatal("expected the same booking instance")
	}
	if got.Status != model.BookingStatusPending {
		t.Fatalf("booking status must stay pending, got %s", got.Status)
	}
	if userRepo.calls != 1 {
		t.Fatalf("expected 1 user repo call, got %d", userRepo.calls)
	}
	if bookingRepo.getCalls != 1 {
		t.Fatalf("expected 1 GetByID call, got %d", bookingRepo.getCalls)
	}
	if bookingRepo.updateCalls != 1 {
		t.Fatalf("expected 1 UpdateWithOutbox call, got %d", bookingRepo.updateCalls)
	}
	if bookingRepo.updated != booking {
		t.Fatal("repository did not receive the booking")
	}
	if bookingRepo.outbox == nil {
		t.Fatal("expected outbox event")
	}
	if bookingRepo.outbox.EventType != ports.OutboxBookingPayRequest {
		t.Fatalf("unexpected outbox type: %s", bookingRepo.outbox.EventType)
	}
	if !bookingRepo.outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", bookingRepo.outbox.CreatedAt)
	}

	var payload PayRequestPayload
	if err := json.Unmarshal(bookingRepo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected booking_id: %s", payload.BookingID)
	}
	if payload.UserID != uuid.UUID(userID).String() {
		t.Fatalf("unexpected user_id: %s", payload.UserID)
	}
	if payload.EventID != uuid.UUID(booking.EventID).String() {
		t.Fatalf("unexpected event_id: %s", payload.EventID)
	}
	if len(payload.SeatIDs) != 2 {
		t.Fatalf("unexpected seat_ids: %+v", payload.SeatIDs)
	}
	for i, seat := range booking.Seats {
		if payload.SeatIDs[i] != uuid.UUID(seat.ID).String() {
			t.Fatalf("unexpected seat_ids[%d]: %s", i, payload.SeatIDs[i])
		}
	}
	if payload.TotalPrice != booking.TotalPrice {
		t.Fatalf("unexpected total_price: %d", payload.TotalPrice)
	}
	if payload.Status != model.BookingStatusPending {
		t.Fatalf("unexpected status: %s", payload.Status)
	}
	if !payload.ExpiresAt.Equal(booking.ExpiresAt) {
		t.Fatalf("unexpected expires_at: %v", payload.ExpiresAt)
	}
	if payload.IdempotencyKey != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected idempotency_key: %s", payload.IdempotencyKey)
	}
	if !payload.RequestedAt.Equal(now) {
		t.Fatalf("unexpected requested_at: %v", payload.RequestedAt)
	}
}

func TestPayBooking_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()

	tests := []struct {
		name            string
		user            *model.User
		userErr         error
		booking         *model.Booking
		getErr          error
		updateErr       error
		inputUserID     model.UserID
		wantErr         error
		wantGetCalls    int
		wantUpdateCalls int
	}{
		{
			name:            "пользователь не найден",
			inputUserID:     userID,
			wantErr:         model.ErrNotFound,
			wantGetCalls:    0,
			wantUpdateCalls: 0,
		},
		{
			name:            "ошибка загрузки пользователя",
			userErr:         errors.New("db error"),
			inputUserID:     userID,
			wantErr:         errors.New("db error"),
			wantGetCalls:    0,
			wantUpdateCalls: 0,
		},
		{
			name:            "роль не клиент",
			user:            &model.User{ID: userID, Role: model.RoleOwner},
			inputUserID:     userID,
			wantErr:         model.ErrForbidden,
			wantGetCalls:    0,
			wantUpdateCalls: 0,
		},
		{
			name:            "бронь не найдена",
			user:            &model.User{ID: userID, Role: model.RoleClient},
			inputUserID:     userID,
			wantErr:         model.ErrNotFound,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name:            "ошибка загрузки брони",
			user:            &model.User{ID: userID, Role: model.RoleClient},
			getErr:          errors.New("db error"),
			inputUserID:     userID,
			wantErr:         errors.New("db error"),
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name:            "чужая бронь не раскрывается",
			user:            &model.User{ID: userID, Role: model.RoleClient},
			booking:         makePayTestBooking(model.NewUserID(), now),
			inputUserID:     userID,
			wantErr:         model.ErrNotFound,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name: "нельзя оплатить уже оплаченную бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePayTestBooking(userID, now)
				b.Status = model.BookingStatusPaid
				return b
			}(),
			inputUserID:     userID,
			wantErr:         model.ErrBookingPay,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name: "нельзя оплатить отменённую бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePayTestBooking(userID, now)
				b.Status = model.BookingStatusCancelled
				return b
			}(),
			inputUserID:     userID,
			wantErr:         model.ErrBookingPay,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name: "нельзя оплатить неудачную бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePayTestBooking(userID, now)
				b.Status = model.BookingStatusFailed
				return b
			}(),
			inputUserID:     userID,
			wantErr:         model.ErrBookingPay,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name: "холд истёк ровно в момент оплаты",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePayTestBooking(userID, now)
				b.ExpiresAt = now
				return b
			}(),
			inputUserID:     userID,
			wantErr:         model.ErrBookingExpired,
			wantGetCalls:    1,
			wantUpdateCalls: 0,
		},
		{
			name:            "ошибка репозитория при сохранении",
			user:            &model.User{ID: userID, Role: model.RoleClient},
			booking:         makePayTestBooking(userID, now),
			updateErr:       errors.New("db error"),
			inputUserID:     userID,
			wantErr:         errors.New("db error"),
			wantGetCalls:    1,
			wantUpdateCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userRepo := &payFakeUserRepo{user: tc.user, err: tc.userErr}
			bookingRepo := &payFakeBookingRepo{
				booking:   tc.booking,
				getErr:    tc.getErr,
				updateErr: tc.updateErr,
			}
			uc := NewPayUseCase(bookingRepo, userRepo)

			bookingID := model.NewBookingID()
			if tc.booking != nil {
				bookingID = tc.booking.ID
			}

			got, err := uc.Execute(context.Background(), PayInput{
				UserID:    tc.inputUserID,
				BookingID: bookingID,
				Now:       now,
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
			if bookingRepo.updateCalls != tc.wantUpdateCalls {
				t.Fatalf("expected %d UpdateWithOutbox calls, got %d", tc.wantUpdateCalls, bookingRepo.updateCalls)
			}
			if tc.wantUpdateCalls == 0 && bookingRepo.outbox != nil {
				t.Fatal("outbox must not be created on validation failure")
			}
		})
	}
}

func TestPayBooking_Execute_RepeatRequestsUseSameIdempotencyKey(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePayTestBooking(userID, now)

	userRepo := &payFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &payFakeBookingRepo{booking: booking}
	uc := NewPayUseCase(bookingRepo, userRepo)

	for i := 0; i < 2; i++ {
		if _, err := uc.Execute(context.Background(), PayInput{
			UserID:    userID,
			BookingID: booking.ID,
			Now:       now,
		}); err != nil {
			t.Fatalf("unexpected error on request %d: %v", i+1, err)
		}
	}

	if len(bookingRepo.outboxes) != 2 {
		t.Fatalf("expected 2 outbox events, got %d", len(bookingRepo.outboxes))
	}
	if bookingRepo.outboxes[0].ID == bookingRepo.outboxes[1].ID {
		t.Fatal("outbox events must have different message ids")
	}

	payloads := make([]PayRequestPayload, len(bookingRepo.outboxes))
	for i, outbox := range bookingRepo.outboxes {
		if err := json.Unmarshal(outbox.Payload, &payloads[i]); err != nil {
			t.Fatalf("invalid payload %d: %v", i, err)
		}
	}
	if payloads[0].IdempotencyKey != payloads[1].IdempotencyKey {
		t.Fatalf("idempotency_key must be stable: %q vs %q",
			payloads[0].IdempotencyKey, payloads[1].IdempotencyKey)
	}
	if payloads[0].IdempotencyKey != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected idempotency_key: %s", payloads[0].IdempotencyKey)
	}
}

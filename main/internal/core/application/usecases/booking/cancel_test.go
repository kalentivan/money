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

type cancelFakeUserRepo struct {
	user  *model.User
	err   error
	calls int
}

func (f *cancelFakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

type cancelFakeBookingRepo struct {
	booking    *model.Booking
	getErr     error
	cancelErr  error
	getCalls   int
	cancelCall int
	saved      *model.Booking
	outbox     *ports.Outbox
}

func (f *cancelFakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.getCalls++
	if f.booking != nil && f.booking.ID != id {
		return nil, nil
	}
	return f.booking, f.getErr
}

func (f *cancelFakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) UpdateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) CancelWithOutbox(_ context.Context, booking *model.Booking, event *ports.Outbox) error {
	f.cancelCall++
	f.saved = booking
	f.outbox = event
	return f.cancelErr
}

func (f *cancelFakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *cancelFakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func makePendingBooking(userID model.UserID, now time.Time) *model.Booking {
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

func TestCancelBooking_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePendingBooking(userID, now)

	userRepo := &cancelFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &cancelFakeBookingRepo{booking: booking}
	uc := NewCancelUseCase(bookingRepo, userRepo)

	got, err := uc.Execute(context.Background(), CancelInput{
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
	if got.Status != model.BookingStatusCancelled {
		t.Fatalf("expected cancelled status, got %s", got.Status)
	}
	if userRepo.calls != 1 {
		t.Fatalf("expected 1 user repo call, got %d", userRepo.calls)
	}
	if bookingRepo.getCalls != 1 {
		t.Fatalf("expected 1 GetByID call, got %d", bookingRepo.getCalls)
	}
	if bookingRepo.cancelCall != 1 {
		t.Fatalf("expected 1 CancelWithOutbox call, got %d", bookingRepo.cancelCall)
	}
	if bookingRepo.saved != booking {
		t.Fatal("repository did not receive cancelled booking")
	}
	if bookingRepo.outbox == nil {
		t.Fatal("expected outbox event")
	}
	if bookingRepo.outbox.EventType != ports.OutboxBookingCancelled {
		t.Fatalf("unexpected outbox type: %s", bookingRepo.outbox.EventType)
	}
	if !bookingRepo.outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", bookingRepo.outbox.CreatedAt)
	}

	var payload CancelledPayload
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
	if payload.Status != model.BookingStatusCancelled {
		t.Fatalf("unexpected status: %s", payload.Status)
	}
	if !payload.CancelledAt.Equal(now) {
		t.Fatalf("unexpected cancelled_at: %v", payload.CancelledAt)
	}
	if len(payload.SeatIDs) != 2 {
		t.Fatalf("unexpected seat_ids: %+v", payload.SeatIDs)
	}
}

func TestCancelBooking_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()

	tests := []struct {
		name         string
		user         *model.User
		userErr      error
		booking      *model.Booking
		getErr       error
		cancelErr    error
		inputUserID  model.UserID
		wantErr      error
		wantGetCalls int
		wantCancel   int
	}{
		{
			name:         "пользователь не найден",
			userErr:      model.ErrNotFound,
			inputUserID:  userID,
			wantErr:      model.ErrNotFound,
			wantGetCalls: 0,
			wantCancel:   0,
		},
		{
			name:         "ошибка загрузки пользователя",
			userErr:      errors.New("db error"),
			inputUserID:  userID,
			wantErr:      errors.New("db error"),
			wantGetCalls: 0,
			wantCancel:   0,
		},
		{
			name:         "роль не клиент",
			user:         &model.User{ID: userID, Role: model.RoleOwner},
			inputUserID:  userID,
			wantErr:      model.ErrForbidden,
			wantGetCalls: 0,
			wantCancel:   0,
		},
		{
			name:         "бронь не найдена",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			inputUserID:  userID,
			wantErr:      model.ErrNotFound,
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name:         "ошибка загрузки брони",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			getErr:       errors.New("db error"),
			inputUserID:  userID,
			wantErr:      errors.New("db error"),
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name:         "чужая бронь не раскрывается",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			booking:      makePendingBooking(model.NewUserID(), now),
			inputUserID:  userID,
			wantErr:      model.ErrNotFound,
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name: "нельзя отменить оплаченную бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePendingBooking(userID, now)
				b.Status = model.BookingStatusPaid
				return b
			}(),
			inputUserID:  userID,
			wantErr:      model.ErrBookingCancel,
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name: "нельзя отменить уже отменённую бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePendingBooking(userID, now)
				b.Status = model.BookingStatusCancelled
				return b
			}(),
			inputUserID:  userID,
			wantErr:      model.ErrBookingCancel,
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name: "нельзя отменить неудачную бронь",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePendingBooking(userID, now)
				b.Status = model.BookingStatusFailed
				return b
			}(),
			inputUserID:  userID,
			wantErr:      model.ErrBookingCancel,
			wantGetCalls: 1,
			wantCancel:   0,
		},
		{
			name:         "ошибка репозитория при сохранении",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			booking:      makePendingBooking(userID, now),
			cancelErr:    errors.New("db error"),
			inputUserID:  userID,
			wantErr:      errors.New("db error"),
			wantGetCalls: 1,
			wantCancel:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userRepo := &cancelFakeUserRepo{user: tc.user, err: tc.userErr}
			bookingRepo := &cancelFakeBookingRepo{booking: tc.booking, getErr: tc.getErr, cancelErr: tc.cancelErr}
			uc := NewCancelUseCase(bookingRepo, userRepo)

			bookingID := model.NewBookingID()
			if tc.booking != nil {
				bookingID = tc.booking.ID
			}

			_, err := uc.Execute(context.Background(), CancelInput{
				UserID:    tc.inputUserID,
				BookingID: bookingID,
				Now:       now,
			})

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
			if bookingRepo.cancelCall != tc.wantCancel {
				t.Fatalf("expected %d CancelWithOutbox calls, got %d", tc.wantCancel, bookingRepo.cancelCall)
			}
			if tc.wantCancel == 0 && bookingRepo.outbox != nil {
				t.Fatal("outbox must not be created on failure")
			}
		})
	}
}

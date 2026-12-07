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

type promoFakeUserRepo struct {
	user  *model.User
	err   error
	calls int
}

func (f *promoFakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

type promoFakeBookingRepo struct {
	booking   *model.Booking
	getErr    error
	updateErr error

	getCalls    int
	updateCalls int
	updated     *model.Booking
	outbox      *ports.Outbox
}

func (f *promoFakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *promoFakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errors.New("not implemented")
}

func (f *promoFakeBookingRepo) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.booking != nil && f.booking.ID != id {
		return nil, nil
	}
	return f.booking, nil
}

func (f *promoFakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *promoFakeBookingRepo) UpdateWithOutbox(_ context.Context, booking *model.Booking, event *ports.Outbox) error {
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updated = booking
	f.outbox = event
	return nil
}

func (f *promoFakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *promoFakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *promoFakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errors.New("not implemented")
}

func (f *promoFakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *promoFakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *promoFakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *promoFakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

type promoFixedRandom struct {
	float64Val float64
	intnVal    int
}

func (r promoFixedRandom) Intn(int) int     { return r.intnVal }
func (r promoFixedRandom) Float64() float64 { return r.float64Val }

func makePromoTestBooking(userID model.UserID, now time.Time) *model.Booking {
	eventID := model.NewEventID()
	return &model.Booking{
		ID:      model.NewBookingID(),
		UserID:  userID,
		EventID: eventID,
		Seats: []model.Seat{
			{ID: model.NewSeatID(), EventID: eventID, Price: 1000, Status: model.SeatStatusBooked},
		},
		Status:     model.BookingStatusPending,
		TotalPrice: 1000,
		ExpiresAt:  now.Add(10 * time.Minute),
		CreatedAt:  now.Add(-time.Minute),
	}
}

func TestApplyPromoCode_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePromoTestBooking(userID, now)

	userRepo := &promoFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &promoFakeBookingRepo{booking: booking}
	uc := NewApplyPromoCodeUseCase(bookingRepo, userRepo, promoFixedRandom{float64Val: 0.1, intnVal: 5}) // 10%

	got, err := uc.Execute(context.Background(), ApplyPromoCodeInput{
		UserID:    userID,
		BookingID: booking.ID,
		PromoCode: "SALE10",
		Now:       now,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != booking {
		t.Fatal("expected the same booking instance")
	}
	if got.Status != model.BookingStatusPending {
		t.Fatalf("status must stay pending, got %s", got.Status)
	}
	if got.PromoCode != "SALE10" || got.DiscountPercent != 10 || got.TotalPrice != 900 {
		t.Fatalf("unexpected booking state: promo=%q discount=%d total=%d", got.PromoCode, got.DiscountPercent, got.TotalPrice)
	}
	if userRepo.calls != 1 || bookingRepo.getCalls != 1 || bookingRepo.updateCalls != 1 {
		t.Fatalf("unexpected calls: user=%d get=%d update=%d", userRepo.calls, bookingRepo.getCalls, bookingRepo.updateCalls)
	}
	if bookingRepo.updated != booking {
		t.Fatal("repository did not receive the booking")
	}
	if bookingRepo.outbox == nil {
		t.Fatal("expected outbox event")
	}
	if bookingRepo.outbox.EventType != ports.OutboxBookingPromoApplied {
		t.Fatalf("unexpected outbox type: %s", bookingRepo.outbox.EventType)
	}
	if !bookingRepo.outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", bookingRepo.outbox.CreatedAt)
	}

	var payload PromoAppliedPayload
	if err := json.Unmarshal(bookingRepo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() || payload.UserID != uuid.UUID(userID).String() || payload.EventID != uuid.UUID(booking.EventID).String() {
		t.Fatalf("unexpected payload ids: %+v", payload)
	}
	if payload.PromoCode != "SALE10" || payload.DiscountPercent != 10 || payload.TotalPrice != 900 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.Status != model.BookingStatusPending || !payload.AppliedAt.Equal(now) {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestApplyPromoCode_Execute_DeniedByRandom_Persisted(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePromoTestBooking(userID, now)

	userRepo := &promoFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &promoFakeBookingRepo{booking: booking}
	uc := NewApplyPromoCodeUseCase(bookingRepo, userRepo, promoFixedRandom{float64Val: 0.99, intnVal: 0})

	got, err := uc.Execute(context.Background(), ApplyPromoCodeInput{
		UserID:    userID,
		BookingID: booking.ID,
		PromoCode: "SALE10",
		Now:       now,
	})
	if !errors.Is(err, model.ErrBookingApplyPromo) {
		t.Fatalf("expected ErrBookingApplyPromo, got %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil booking on denied attempt, got %+v", got)
	}
	if booking.PromoCode != model.PromoCodeDenied {
		t.Fatalf("expected denied marker, got %q", booking.PromoCode)
	}
	if booking.TotalPrice != 1000 || booking.DiscountPercent != 0 {
		t.Fatalf("price must not change on denied: total=%d discount=%d", booking.TotalPrice, booking.DiscountPercent)
	}
	if bookingRepo.updateCalls != 1 {
		t.Fatalf("denied attempt must be persisted, got %d updates", bookingRepo.updateCalls)
	}
	if bookingRepo.outbox == nil || bookingRepo.outbox.EventType != ports.OutboxBookingPromoDenied {
		t.Fatalf("expected promo denied outbox, got %+v", bookingRepo.outbox)
	}

	var payload PromoDeniedPayload
	if err := json.Unmarshal(bookingRepo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID != uuid.UUID(booking.ID).String() || payload.UserID != uuid.UUID(userID).String() || payload.EventID != uuid.UUID(booking.EventID).String() {
		t.Fatalf("unexpected payload ids: %+v", payload)
	}
	if payload.PromoCode != "SALE10" || payload.TotalPrice != 1000 || payload.Status != model.BookingStatusPending {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if !payload.DeniedAt.Equal(now) {
		t.Fatalf("unexpected denied_at: %v", payload.DeniedAt)
	}
}

func TestApplyPromoCode_Execute_Validation(t *testing.T) {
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
		promoCode       string
		wantErr         error
		wantGetCalls    int
		wantUpdateCalls int
	}{
		{
			name:        "пользователь не найден",
			inputUserID: userID,
			promoCode:   "SALE10",
			wantErr:     model.ErrNotFound,
		},
		{
			name:        "ошибка загрузки пользователя",
			userErr:     errors.New("db error"),
			inputUserID: userID,
			promoCode:   "SALE10",
			wantErr:     errors.New("db error"),
		},
		{
			name:        "роль не клиент",
			user:        &model.User{ID: userID, Role: model.RoleOwner},
			inputUserID: userID,
			promoCode:   "SALE10",
			wantErr:     model.ErrForbidden,
		},
		{
			name:         "бронь не найдена",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrNotFound,
			wantGetCalls: 1,
		},
		{
			name:         "ошибка загрузки брони",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			getErr:       errors.New("db error"),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      errors.New("db error"),
			wantGetCalls: 1,
		},
		{
			name:         "чужая бронь не раскрывается",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			booking:      makePromoTestBooking(model.NewUserID(), now),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrNotFound,
			wantGetCalls: 1,
		},
		{
			name: "бронь уже оплачена",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePromoTestBooking(userID, now)
				b.Status = model.BookingStatusPaid
				return b
			}(),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrBookingApplyPromo,
			wantGetCalls: 1,
		},
		{
			name: "холд истёк",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePromoTestBooking(userID, now)
				b.ExpiresAt = now.Add(-time.Second)
				return b
			}(),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrBookingExpired,
			wantGetCalls: 1,
		},
		{
			name: "граница ExpiresAt считается истёкшей",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePromoTestBooking(userID, now)
				b.ExpiresAt = now
				return b
			}(),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrBookingExpired,
			wantGetCalls: 1,
		},
		{
			name:         "пустой промокод",
			user:         &model.User{ID: userID, Role: model.RoleClient},
			booking:      makePromoTestBooking(userID, now),
			inputUserID:  userID,
			promoCode:    "",
			wantErr:      model.ErrBookingApplyPromo,
			wantGetCalls: 1,
		},
		{
			name: "промокод уже применён",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePromoTestBooking(userID, now)
				b.PromoCode = "OLD"
				b.DiscountPercent = 10
				b.TotalPrice = 900
				return b
			}(),
			inputUserID:  userID,
			promoCode:    "NEW",
			wantErr:      model.ErrBookingApplyPromo,
			wantGetCalls: 1,
		},
		{
			name: "повтор после отказа не создаёт второй outbox",
			user: &model.User{ID: userID, Role: model.RoleClient},
			booking: func() *model.Booking {
				b := makePromoTestBooking(userID, now)
				b.PromoCode = model.PromoCodeDenied
				return b
			}(),
			inputUserID:  userID,
			promoCode:    "SALE10",
			wantErr:      model.ErrBookingApplyPromo,
			wantGetCalls: 1,
		},
		{
			name:            "ошибка сохранения",
			user:            &model.User{ID: userID, Role: model.RoleClient},
			booking:         makePromoTestBooking(userID, now),
			updateErr:       errors.New("db error"),
			inputUserID:     userID,
			promoCode:       "SALE10",
			wantErr:         errors.New("db error"),
			wantGetCalls:    1,
			wantUpdateCalls: 1,
		},
	}

	random := promoFixedRandom{float64Val: 0.1, intnVal: 5} // 10%

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userRepo := &promoFakeUserRepo{user: tc.user, err: tc.userErr}
			bookingRepo := &promoFakeBookingRepo{booking: tc.booking, getErr: tc.getErr, updateErr: tc.updateErr}
			uc := NewApplyPromoCodeUseCase(bookingRepo, userRepo, random)

			bookingID := model.NewBookingID()
			if tc.booking != nil {
				bookingID = tc.booking.ID
			}

			got, err := uc.Execute(context.Background(), ApplyPromoCodeInput{
				UserID:    tc.inputUserID,
				BookingID: bookingID,
				PromoCode: tc.promoCode,
				Now:       now,
			})
			if got != nil {
				t.Fatalf("expected nil booking, got %+v", got)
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
		})
	}
}

func TestApplyPromoCode_Execute_UpdateErrorOnDenied(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePromoTestBooking(userID, now)

	userRepo := &promoFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &promoFakeBookingRepo{booking: booking, updateErr: errors.New("db error")}
	uc := NewApplyPromoCodeUseCase(bookingRepo, userRepo, promoFixedRandom{float64Val: 0.99, intnVal: 0})

	_, err := uc.Execute(context.Background(), ApplyPromoCodeInput{
		UserID:    userID,
		BookingID: booking.ID,
		PromoCode: "SALE10",
		Now:       now,
	})
	if err == nil || err.Error() != "db error" {
		t.Fatalf("expected db error, got %v", err)
	}
	if bookingRepo.updateCalls != 1 {
		t.Fatalf("expected 1 UpdateWithOutbox call, got %d", bookingRepo.updateCalls)
	}
	if booking.PromoCode != model.PromoCodeDenied {
		t.Fatalf("domain denial should have marked booking, got %q", booking.PromoCode)
	}
}

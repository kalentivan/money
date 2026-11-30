package domainModel

import (
	"errors"
	"testing"
	"time"

	"uuid"
)

// --- helpers ---

func newSeat(status SeatStatus, price Money, eventID EventID) Seat {
	return Seat{ID: NewSeatID(), Status: status, Price: price, EventID: eventID}
}

func newEventID() EventID {
	return EventID(uuid.New())
}

func newUserID() UserID {
	return UserID(uuid.New())
}

// --- Mock RandomGenerator ---

type mockRandom struct {
	float64Val float64
	intnVal    int
}

func (m *mockRandom) Intn(n int) int   { return m.intnVal }
func (m *mockRandom) Float64() float64 { return m.float64Val }

// --- TestNewBooking ---

func TestNewBooking(t *testing.T) {
	userID := newUserID()
	eventID := newEventID()

	seat := newSeat(SeatStatusFree, 1000, eventID)

	cases := []struct {
		name    string
		seats   []Seat
		wantErr error
	}{
		{
			name:    "пустой список мест",
			seats:   []Seat{},
			wantErr: ErrEmptySeats,
		},
		{
			name: "дублирующееся место",
			seats: []Seat{
				seat,
				seat,
			},
			wantErr: ErrDuplicateSeat,
		},
		{
			name: "место уже забронировано",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusBooked, 1000, eventID),
			},
			wantErr: ErrSeatUnenabled,
		},
		{
			name: "место продано",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusOccupy, 1000, eventID),
			},
			wantErr: ErrSeatUnenabled,
		},
		{
			name: "валидный набор из одного места",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
			},
			wantErr: nil,
		},
		{
			name: "валидный набор из нескольких мест",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusFree, 2000, eventID),
				newSeat(SeatStatusFree, 1500, eventID),
			},
			wantErr: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := NewBooking(userID, eventID, tc.seats, time.Now())
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("NewBooking() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				if b != nil {
					t.Errorf("expected nil booking on error, got %+v", b)
				}
				return
			}
			if b == nil {
				t.Fatal("expected non-nil booking")
			}
			if b.UserID != userID {
				t.Errorf("UserID = %v, want %v", b.UserID, userID)
			}
			if b.EventID != eventID {
				t.Errorf("EventID = %v, want %v", b.EventID, eventID)
			}
			if b.Status != BookingStatusPending {
				t.Errorf("Status = %s, want %s", b.Status, BookingStatusPending)
			}
			// Проверка суммы
			var expectedTotal Money
			for _, s := range tc.seats {
				expectedTotal += s.Price
			}
			if b.TotalPrice != expectedTotal {
				t.Errorf("TotalPrice = %v, want %v", b.TotalPrice, expectedTotal)
			}
			// Проверка ExpiresAt
			expectedExpires := b.CreatedAt.Add(DefaultBookingDuration)
			if !b.ExpiresAt.Equal(expectedExpires) {
				t.Errorf("ExpiresAt = %v, want %v", b.ExpiresAt, expectedExpires)
			}
		})
	}
}

// --- TestBooking_Cancel ---

func TestBooking_Cancel(t *testing.T) {
	cases := []struct {
		name       string
		status     BookingStatus
		wantErr    error
		wantStatus BookingStatus
	}{
		{
			name:       "отмена активной брони",
			status:     BookingStatusPending,
			wantStatus: BookingStatusCancelled,
		},
		{
			name:       "нельзя отменить оплаченную бронь",
			status:     BookingStatusPaid,
			wantErr:    ErrInvalidBookingState,
			wantStatus: BookingStatusPaid,
		},
		{
			name:       "нельзя отменить уже отменённую бронь",
			status:     BookingStatusCancelled,
			wantErr:    ErrInvalidBookingState,
			wantStatus: BookingStatusCancelled,
		},
		{
			name:       "нельзя отменить неудачную бронь",
			status:     BookingStatusFailed,
			wantErr:    ErrInvalidBookingState,
			wantStatus: BookingStatusFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:     NewBookingID(),
				Status: tc.status,
			}
			err := b.Cancel()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Cancel() error = %v, want %v", err, tc.wantErr)
			}
			if b.Status != tc.wantStatus {
				t.Errorf("Status = %s, want %s", b.Status, tc.wantStatus)
			}
		})
	}
}

// --- TestBooking_MarkAsFailed ---

func TestBooking_MarkAsFailed(t *testing.T) {
	cases := []struct {
		name       string
		status     BookingStatus
		wantStatus BookingStatus
	}{
		{
			name:       "из pending в failed",
			status:     BookingStatusPending,
			wantStatus: BookingStatusFailed,
		},
		{
			name:       "из paid в failed (граничный случай истечения при оплате)",
			status:     BookingStatusPaid,
			wantStatus: BookingStatusFailed,
		},
		{
			name:       "из failed в failed (идемпотентно)",
			status:     BookingStatusFailed,
			wantStatus: BookingStatusFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:     NewBookingID(),
				Status: tc.status,
			}
			b.MarkAsFailed()
			if b.Status != tc.wantStatus {
				t.Errorf("Status = %s, want %s", b.Status, tc.wantStatus)
			}
		})
	}
}

// --- TestBooking_ApplyPromoCode ---

func TestBooking_ApplyPromoCode(t *testing.T) {
	expiresAt := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name           string
		status         BookingStatus
		code           string
		existingPromo  string
		randomFloat    float64
		randomInt      int
		initialPrice   Money
		wantErr        error
		wantPromo      string
		wantDiscount   int
		wantTotalPrice Money
	}{
		{
			name:           "пустой промокод",
			status:         BookingStatusPending,
			code:           "",
			randomFloat:    0.0,
			initialPrice:   10000,
			wantErr:        ErrPromoNotValid,
			wantTotalPrice: 10000,
		},
		{
			name:           "промокод уже применён",
			status:         BookingStatusPending,
			code:           "NEWCODE",
			existingPromo:  "OLDCODE",
			randomFloat:    0.0,
			initialPrice:   10000,
			wantErr:        ErrPromoAlreadyApplied,
			wantPromo:      "OLDCODE",
			wantTotalPrice: 10000,
		},
		{
			name:           "нельзя применить к оплаченной брони",
			status:         BookingStatusPaid,
			code:           "CODE",
			randomFloat:    0.0,
			initialPrice:   10000,
			wantErr:        ErrInvalidBookingState,
			wantTotalPrice: 10000,
		},
		{
			name:           "нельзя применить к отменённой брони",
			status:         BookingStatusCancelled,
			code:           "CODE",
			randomFloat:    0.0,
			initialPrice:   10000,
			wantErr:        ErrInvalidBookingState,
			wantTotalPrice: 10000,
		},
		{
			name:           "нельзя применить к неудачной брони",
			status:         BookingStatusFailed,
			code:           "CODE",
			randomFloat:    0.0,
			initialPrice:   10000,
			wantErr:        ErrInvalidBookingState,
			wantTotalPrice: 10000,
		},
		{
			name:           "промокод не применился (случайность >= 0.5)",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.5,
			initialPrice:   10000,
			wantErr:        ErrPromoNotApplicable,
			wantTotalPrice: 10000,
		},
		{
			name:           "промокод не применился (случайность 0.99)",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.99,
			initialPrice:   10000,
			wantErr:        ErrPromoNotApplicable,
			wantTotalPrice: 10000,
		},
		{
			name:           "промокод применён с минимальной скидкой 5%",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.0,
			randomInt:      0, // MinPromoDiscountPercent + 0 = 5
			initialPrice:   10000,
			wantPromo:      "CODE",
			wantDiscount:   5,
			wantTotalPrice: 9500, // 10000 * 95 / 100
		},
		{
			name:           "промокод применён с максимальной скидкой 15%",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.49,
			randomInt:      10, // MinPromoDiscountPercent + 10 = 15
			initialPrice:   10000,
			wantPromo:      "CODE",
			wantDiscount:   15,
			wantTotalPrice: 8500, // 10000 * 85 / 100
		},
		{
			name:           "промокод применён со средней скидкой 10%",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.3,
			randomInt:      5, // MinPromoDiscountPercent + 5 = 10
			initialPrice:   10000,
			wantPromo:      "CODE",
			wantDiscount:   10,
			wantTotalPrice: 9000, // 10000 * 90 / 100
		},
		{
			name:           "промокод с некруглой ценой",
			status:         BookingStatusPending,
			code:           "CODE",
			randomFloat:    0.1,
			randomInt:      5, // 10%
			initialPrice:   9999,
			wantPromo:      "CODE",
			wantDiscount:   10,
			wantTotalPrice: 8999, // 9999 * 90 / 100 = 8999 (integer division)
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:         NewBookingID(),
				Status:     tc.status,
				TotalPrice: tc.initialPrice,
				ExpiresAt:  expiresAt,
				PromoCode:  tc.existingPromo,
			}

			rng := &mockRandom{
				float64Val: tc.randomFloat,
				intnVal:    tc.randomInt,
			}

			err := b.ApplyPromoCode(tc.code, rng)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ApplyPromoCode() error = %v, want %v", err, tc.wantErr)
			}
			if b.PromoCode != tc.wantPromo {
				t.Errorf("PromoCode = %q, want %q", b.PromoCode, tc.wantPromo)
			}
			if b.DiscountPercent != tc.wantDiscount {
				t.Errorf("DiscountPercent = %d, want %d", b.DiscountPercent, tc.wantDiscount)
			}
			if b.TotalPrice != tc.wantTotalPrice {
				t.Errorf("TotalPrice = %v, want %v", b.TotalPrice, tc.wantTotalPrice)
			}
		})
	}
}

package model

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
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
		name          string
		seats         []Seat
		expectedError error
	}{
		{
			name:          "пустой список мест",
			seats:         []Seat{},
			expectedError: ErrBookingCannotBeCreated,
		},
		{
			name: "дублирующееся место",
			seats: []Seat{
				seat,
				seat,
			},
			expectedError: ErrBookingCannotBeCreated,
		},
		{
			name: "место уже забронировано",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusBooked, 1000, eventID),
			},
			expectedError: ErrBookingCannotBeCreated,
		},
		{
			name: "место продано",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusOccupy, 1000, eventID),
			},
			expectedError: ErrBookingCannotBeCreated,
		},
		{
			name: "валидный набор из одного места",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
			},
			expectedError: nil,
		},
		{
			name: "валидный набор из нескольких мест",
			seats: []Seat{
				newSeat(SeatStatusFree, 1000, eventID),
				newSeat(SeatStatusFree, 2000, eventID),
				newSeat(SeatStatusFree, 1500, eventID),
			},
			expectedError: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := NewBooking(userID, eventID, tc.seats, time.Now())
			if !errors.Is(err, tc.expectedError) {
				t.Fatalf("Expected error %v, got %v", tc.expectedError, err)
			}
			if tc.expectedError != nil {
				if b != nil {
					t.Errorf("Expected nil booking on error, got %+v", b)
				}
				return
			}
			if b == nil {
				t.Fatal("Expected non-nil booking")
			}
			if b.UserID != userID {
				t.Errorf("Expected UserID %v, got %v", userID, b.UserID)
			}
			if b.EventID != eventID {
				t.Errorf("Expected EventID %v, got %v", eventID, b.EventID)
			}
			if b.Status != BookingStatusPending {
				t.Errorf("Expected Status %s, got %s", BookingStatusPending, b.Status)
			}
			// Проверка суммы
			var expectedTotal Money
			for _, s := range tc.seats {
				expectedTotal += s.Price
			}
			if b.TotalPrice != expectedTotal {
				t.Errorf("Expected TotalPrice %v, got %v", expectedTotal, b.TotalPrice)
			}
			// Проверка ExpiresAt
			expectedExpires := b.CreatedAt.Add(DefaultBookingDuration)
			if !b.ExpiresAt.Equal(expectedExpires) {
				t.Errorf("Expected ExpiresAt %v, got %v", expectedExpires, b.ExpiresAt)
			}
		})
	}
}

// --- TestBooking_Cancel ---

func TestBooking_Cancel(t *testing.T) {
	cases := []struct {
		name           string
		status         BookingStatus
		expectedError  error
		expectedStatus BookingStatus
	}{
		{
			name:           "отмена активной брони",
			status:         BookingStatusPending,
			expectedStatus: BookingStatusCancelled,
		},
		{
			name:           "нельзя отменить оплаченную бронь",
			status:         BookingStatusPaid,
			expectedError:  ErrBookingCancel,
			expectedStatus: BookingStatusPaid,
		},
		{
			name:           "нельзя отменить уже отменённую бронь",
			status:         BookingStatusCancelled,
			expectedError:  ErrBookingCancel,
			expectedStatus: BookingStatusCancelled,
		},
		{
			name:           "нельзя отменить неудачную бронь",
			status:         BookingStatusFailed,
			expectedError:  ErrBookingCancel,
			expectedStatus: BookingStatusFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:     NewBookingID(),
				Status: tc.status,
			}
			err := b.Cancel()
			if !errors.Is(err, tc.expectedError) {
				t.Fatalf("Expected error %v, got %v", tc.expectedError, err)
			}
			if b.Status != tc.expectedStatus {
				t.Errorf("Expected Status %s, got %s", tc.expectedStatus, b.Status)
			}
		})
	}
}

// --- TestBooking_MarkAsFailed ---

func TestBooking_MarkAsFailed(t *testing.T) {
	cases := []struct {
		name           string
		status         BookingStatus
		expectedStatus BookingStatus
	}{
		{
			name:           "из pending в failed",
			status:         BookingStatusPending,
			expectedStatus: BookingStatusFailed,
		},
		{
			name:           "из paid в failed (граничный случай истечения при оплате)",
			status:         BookingStatusPaid,
			expectedStatus: BookingStatusFailed,
		},
		{
			name:           "из failed в failed (идемпотентно)",
			status:         BookingStatusFailed,
			expectedStatus: BookingStatusFailed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:     NewBookingID(),
				Status: tc.status,
			}
			b.MarkAsFailed()
			if b.Status != tc.expectedStatus {
				t.Errorf("Expected Status %s, got %s", tc.expectedStatus, b.Status)
			}
		})
	}
}

// --- TestBooking_ConfirmRefund ---

func TestBooking_ConfirmRefund(t *testing.T) {
	cases := []struct {
		name           string
		status         BookingStatus
		expectedStatus BookingStatus
		expectedError  error
	}{
		{
			name:           "из paid в refunded (возврат клиентом)",
			status:         BookingStatusPaid,
			expectedStatus: BookingStatusRefunded,
		},
		{
			name:           "из failed в refunded (оплата пришла после истечения холда)",
			status:         BookingStatusFailed,
			expectedStatus: BookingStatusRefunded,
		},
		{
			name:           "повторное подтверждение возврата",
			status:         BookingStatusRefunded,
			expectedStatus: BookingStatusRefunded,
			expectedError:  ErrBookingRefundAlreadyConfirmed,
		},
		{
			name:           "неоплаченную бронь вернуть нельзя",
			status:         BookingStatusPending,
			expectedStatus: BookingStatusPending,
			expectedError:  ErrBookingNotRefundable,
		},
		{
			name:           "отменённую до оплаты бронь вернуть нельзя",
			status:         BookingStatusCancelled,
			expectedStatus: BookingStatusCancelled,
			expectedError:  ErrBookingNotRefundable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &Booking{
				ID:     NewBookingID(),
				Status: tc.status,
			}

			err := b.ConfirmRefund()

			if !errors.Is(err, tc.expectedError) {
				t.Errorf("Expected error %v, got %v", tc.expectedError, err)
			}
			if b.Status != tc.expectedStatus {
				t.Errorf("Expected Status %s, got %s", tc.expectedStatus, b.Status)
			}
		})
	}
}

// --- TestBooking_ApplyPromoCode ---

func TestBooking_ApplyPromoCode(t *testing.T) {
	expiresAt := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name               string
		status             BookingStatus
		code               string
		existingPromo      string
		randomFloat        float64
		randomInt          int
		initialPrice       Money
		expectedError      error
		expectedPromo      string
		expectedDiscount   int
		expectedTotalPrice Money
	}{
		{
			name:               "пустой промокод",
			status:             BookingStatusPending,
			code:               "",
			randomFloat:        0.0,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "промокод уже применён",
			status:             BookingStatusPending,
			code:               "NEWCODE",
			existingPromo:      "OLDCODE",
			randomFloat:        0.0,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedPromo:      "OLDCODE",
			expectedTotalPrice: 10000,
		},
		{
			name:               "нельзя применить к оплаченной брони",
			status:             BookingStatusPaid,
			code:               "CODE",
			randomFloat:        0.0,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "нельзя применить к отменённой брони",
			status:             BookingStatusCancelled,
			code:               "CODE",
			randomFloat:        0.0,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "нельзя применить к неудачной брони",
			status:             BookingStatusFailed,
			code:               "CODE",
			randomFloat:        0.0,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "промокод не применился (случайность >= 0.5)",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.5,
			expectedPromo:      PromoCodeDenied,
			initialPrice:       10000,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "промокод не применился (случайность 0.99)",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.99,
			initialPrice:       10000,
			expectedPromo:      PromoCodeDenied,
			expectedError:      ErrBookingApplyPromo,
			expectedTotalPrice: 10000,
		},
		{
			name:               "промокод применён с минимальной скидкой 5%",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.0,
			randomInt:          0, // MinPromoDiscountPercent + 0 = 5
			initialPrice:       10000,
			expectedPromo:      "CODE",
			expectedDiscount:   5,
			expectedTotalPrice: 9500, // 10000 * 95 / 100
		},
		{
			name:               "промокод применён с максимальной скидкой 15%",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.49,
			randomInt:          10, // MinPromoDiscountPercent + 10 = 15
			initialPrice:       10000,
			expectedPromo:      "CODE",
			expectedDiscount:   15,
			expectedTotalPrice: 8500, // 10000 * 85 / 100
		},
		{
			name:               "промокод применён со средней скидкой 10%",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.3,
			randomInt:          5, // MinPromoDiscountPercent + 5 = 10
			initialPrice:       10000,
			expectedPromo:      "CODE",
			expectedDiscount:   10,
			expectedTotalPrice: 9000, // 10000 * 90 / 100
		},
		{
			name:               "промокод с некруглой ценой",
			status:             BookingStatusPending,
			code:               "CODE",
			randomFloat:        0.1,
			randomInt:          5, // 10%
			initialPrice:       9999,
			expectedPromo:      "CODE",
			expectedDiscount:   10,
			expectedTotalPrice: 8999, // 9999 * 90 / 100 = 8999 (integer division)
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
			if !errors.Is(err, tc.expectedError) {
				t.Fatalf("Expected error %v, got %v", tc.expectedError, err)
			}
			if b.PromoCode != tc.expectedPromo {
				t.Errorf("Expected PromoCode %q, got %q", tc.expectedPromo, b.PromoCode)
			}
			if b.DiscountPercent != tc.expectedDiscount {
				t.Errorf("Expected DiscountPercent %d, got %d", b.DiscountPercent, tc.expectedDiscount)
			}
			if b.TotalPrice != tc.expectedTotalPrice {
				t.Errorf("Expected TotalPrice %v, got %v", tc.expectedTotalPrice, b.TotalPrice)
			}
		})
	}
}

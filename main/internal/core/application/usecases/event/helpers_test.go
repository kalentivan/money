package event

import (
	"errors"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// testNow — фиксированное «сейчас» для всех тестов пакета.
var testNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// newEvent собирает мероприятие без валидации, чтобы тесты не зависели от time.Now().
func newEvent(status model.EventStatus, start time.Time, seats ...*model.Seat) *model.Event {
	event := &model.Event{
		ID:        model.NewEventID(),
		OwnerID:   model.NewUserID(),
		Capacity:  len(seats),
		StartTime: start,
		Duration:  time.Hour,
		Status:    status,
		Seats:     seats,
	}
	for _, seat := range seats {
		seat.EventID = event.ID
	}
	return event
}

func newSeat(status model.SeatStatus) *model.Seat {
	return &model.Seat{
		ID:     model.NewSeatID(),
		Price:  1000,
		Status: status,
	}
}

func newPendingBooking(userID model.UserID, eventID model.EventID, seats ...*model.Seat) *model.Booking {
	booking := &model.Booking{
		ID:      model.NewBookingID(),
		UserID:  userID,
		EventID: eventID,
		Status:  model.BookingStatusPending,
	}
	for _, seat := range seats {
		booking.Seats = append(booking.Seats, *seat)
	}
	return booking
}

// wantError проверяет совпадение ошибки с ожидаемой по errors.Is или по тексту.
func wantError(t *testing.T, got, want error) {
	t.Helper()

	if want == nil {
		if got != nil {
			t.Fatalf("unexpected error: %v", got)
		}
		return
	}
	if got == nil {
		t.Fatalf("expected error %v, got nil", want)
	}
	if !errors.Is(got, want) && got.Error() != want.Error() {
		t.Fatalf("expected error %v, got %v", want, got)
	}
}

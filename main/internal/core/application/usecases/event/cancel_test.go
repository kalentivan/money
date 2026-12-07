package event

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

func TestCancelEvent_Execute_Success(t *testing.T) {
	ownerID := model.NewUserID()
	until := testNow.Add(5 * time.Minute)
	seatOne := newSeat(model.SeatStatusBooked)
	seatOne.BookedUntil = &until
	seatTwo := newSeat(model.SeatStatusBooked)
	seatTwo.BookedUntil = &until

	event := newEvent(model.EventStatusPlanned, testNow.Add(time.Hour), seatOne, seatTwo)
	event.OwnerID = ownerID

	clientID := model.NewUserID()
	bookingOne := newPendingBooking(clientID, event.ID, seatOne)
	bookingTwo := newPendingBooking(model.NewUserID(), event.ID, seatTwo)

	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{event: event}
	bookingRepo := &fakeBookingRepo{bookings: []*model.Booking{bookingOne, bookingTwo}}
	uc := NewCancelUseCase(eventRepo, bookingRepo, userRepo)

	err := uc.Execute(context.Background(), CancelInput{
		OwnerID: ownerID,
		EventID: event.ID,
		Now:     testNow,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if userRepo.calls != 1 {
		t.Fatalf("expected 1 user repo call, got %d", userRepo.calls)
	}
	if eventRepo.getCalls != 1 || eventRepo.getID != event.ID {
		t.Fatalf("expected GetByID for event %v, got calls=%d id=%v", event.ID, eventRepo.getCalls, eventRepo.getID)
	}

	if event.Status != model.EventStatusCancelled {
		t.Fatalf("expected cancelled event, got %s", event.Status)
	}
	for i, seat := range event.Seats {
		if seat.Status != model.SeatStatusFree {
			t.Errorf("seat[%d] status: got %s, want %s", i, seat.Status, model.SeatStatusFree)
		}
		if seat.BookedUntil != nil {
			t.Errorf("seat[%d] BookedUntil: got %v, want nil", i, *seat.BookedUntil)
		}
	}

	if bookingRepo.getByStatusCalls != 1 {
		t.Fatalf("expected 1 GetByEventAndStatus call, got %d", bookingRepo.getByStatusCalls)
	}
	if bookingRepo.gotEventID != event.ID {
		t.Fatalf("unexpected event id in GetByEventAndStatus: %v", bookingRepo.gotEventID)
	}
	if bookingRepo.gotStatus != model.BookingStatusPending {
		t.Fatalf("expected pending status filter, got %s", bookingRepo.gotStatus)
	}

	if bookingRepo.updateCalls != 2 {
		t.Fatalf("expected 2 UpdateWithOutbox calls, got %d", bookingRepo.updateCalls)
	}
	if len(bookingRepo.updated) != 2 {
		t.Fatalf("expected 2 updated bookings, got %d", len(bookingRepo.updated))
	}
	for i, booking := range []*model.Booking{bookingOne, bookingTwo} {
		if booking.Status != model.BookingStatusCancelled {
			t.Errorf("booking[%d] status: got %s, want %s", i, booking.Status, model.BookingStatusCancelled)
		}
		if bookingRepo.updated[i] != booking {
			t.Errorf("booking[%d]: repository received unexpected instance", i)
		}
	}

	if len(bookingRepo.outboxes) != 2 {
		t.Fatalf("expected 2 outbox events, got %d", len(bookingRepo.outboxes))
	}
	assertBookingCancelledOutbox(t, bookingRepo.outboxes[0], bookingOne)
	assertBookingCancelledOutbox(t, bookingRepo.outboxes[1], bookingTwo)

	if eventRepo.saveCalls != 1 {
		t.Fatalf("expected 1 Save call, got %d", eventRepo.saveCalls)
	}
	if eventRepo.saved != event {
		t.Fatal("repository did not receive the cancelled event")
	}
}

func TestCancelEvent_Execute_NoPendingBookings(t *testing.T) {
	ownerID := model.NewUserID()
	seat := newSeat(model.SeatStatusBooked)
	event := newEvent(model.EventStatusPlanned, testNow.Add(time.Hour), seat)
	event.OwnerID = ownerID

	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{event: event}
	bookingRepo := &fakeBookingRepo{}
	uc := NewCancelUseCase(eventRepo, bookingRepo, userRepo)

	err := uc.Execute(context.Background(), CancelInput{OwnerID: ownerID, EventID: event.ID, Now: testNow})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if bookingRepo.updateCalls != 0 {
		t.Fatalf("expected no UpdateWithOutbox calls, got %d", bookingRepo.updateCalls)
	}
	if eventRepo.saveCalls != 1 {
		t.Fatalf("expected 1 Save call, got %d", eventRepo.saveCalls)
	}
	if event.Status != model.EventStatusCancelled {
		t.Fatalf("expected cancelled event, got %s", event.Status)
	}
	if seat.Status != model.SeatStatusFree || seat.BookedUntil != nil {
		t.Fatalf("seat must be released, got status=%s bookedUntil=%v", seat.Status, seat.BookedUntil)
	}
}

func TestCancelEvent_Execute_AlreadyCancelled(t *testing.T) {
	ownerID := model.NewUserID()
	seat := newSeat(model.SeatStatusBooked)
	event := newEvent(model.EventStatusCancelled, testNow.Add(time.Hour), seat)
	event.OwnerID = ownerID
	booking := newPendingBooking(model.NewUserID(), event.ID, seat)

	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{event: event}
	bookingRepo := &fakeBookingRepo{bookings: []*model.Booking{booking}}
	uc := NewCancelUseCase(eventRepo, bookingRepo, userRepo)

	err := uc.Execute(context.Background(), CancelInput{OwnerID: ownerID, EventID: event.ID, Now: testNow})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if booking.Status != model.BookingStatusCancelled {
		t.Fatalf("expected booking cancelled, got %s", booking.Status)
	}
	if bookingRepo.updateCalls != 1 {
		t.Fatalf("expected 1 UpdateWithOutbox call, got %d", bookingRepo.updateCalls)
	}
	if eventRepo.saveCalls != 1 {
		t.Fatalf("expected 1 Save call, got %d", eventRepo.saveCalls)
	}
}

func TestCancelEvent_Execute_DefaultNow(t *testing.T) {
	ownerID := model.NewUserID()
	event := newEvent(model.EventStatusPlanned, time.Now().Add(time.Hour))
	event.OwnerID = ownerID

	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{event: event}
	uc := NewCancelUseCase(eventRepo, &fakeBookingRepo{}, userRepo)

	err := uc.Execute(context.Background(), CancelInput{OwnerID: ownerID, EventID: event.ID})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if eventRepo.saveCalls != 1 {
		t.Fatalf("expected 1 Save call, got %d", eventRepo.saveCalls)
	}
}

func TestCancelEvent_Execute_Validation(t *testing.T) {
	ownerID := model.NewUserID()

	tests := []struct {
		name            string
		user            *model.User
		userErr         error
		event           *model.Event
		eventErr        error
		foreign         bool
		bookings        func(*model.Event) []*model.Booking
		getByStatusErr  error
		updateErr       error
		saveErr         error
		wantErr         error
		wantGetEvent    int
		wantGetBookings int
		wantUpdate      int
		wantSave        int
	}{
		{
			name:    "пользователь не найден",
			userErr: model.ErrNotFound,
			wantErr: model.ErrNotFound,
		},
		{
			name:    "ошибка загрузки пользователя",
			userErr: errors.New("db error"),
			wantErr: errors.New("db error"),
		},
		{
			name:    "роль клиента запрещена",
			user:    &model.User{ID: ownerID, Role: model.RoleClient},
			wantErr: model.ErrForbidden,
		},
		{
			name:    "роль контролёра запрещена",
			user:    &model.User{ID: ownerID, Role: model.RoleController},
			wantErr: model.ErrForbidden,
		},
		{
			name:         "мероприятие не найдено",
			eventErr:     model.ErrNotFound,
			wantErr:      model.ErrNotFound,
			wantGetEvent: 1,
		},
		{
			name: "чужое мероприятие не раскрывается",
			event: func() *model.Event {
				event := newEvent(model.EventStatusPlanned, testNow.Add(time.Hour))
				event.OwnerID = model.NewUserID()
				return event
			}(),
			foreign:      true,
			wantErr:      model.ErrForbidden,
			wantGetEvent: 1,
		},
		{
			name:         "мероприятие уже началось",
			event:        newEvent(model.EventStatusPlanned, testNow.Add(-time.Minute)),
			wantErr:      model.ErrEventAlreadyStarted,
			wantGetEvent: 1,
		},
		{
			name:         "мероприятие начинается ровно сейчас",
			event:        newEvent(model.EventStatusPlanned, testNow),
			wantErr:      model.ErrEventAlreadyStarted,
			wantGetEvent: 1,
		},
		{
			name:            "ошибка загрузки броней",
			getByStatusErr:  errors.New("db error"),
			wantErr:         errors.New("db error"),
			wantGetEvent:    1,
			wantGetBookings: 1,
		},
		{
			name: "ошибка сохранения отменённой брони",
			bookings: func(event *model.Event) []*model.Booking {
				return []*model.Booking{
					newPendingBooking(model.NewUserID(), event.ID, newSeat(model.SeatStatusBooked)),
					newPendingBooking(model.NewUserID(), event.ID, newSeat(model.SeatStatusBooked)),
				}
			},
			updateErr:       errors.New("db error"),
			wantErr:         errors.New("db error"),
			wantGetEvent:    1,
			wantGetBookings: 1,
			wantUpdate:      1,
		},
		{
			name: "ошибка сохранения мероприятия",
			bookings: func(event *model.Event) []*model.Booking {
				return []*model.Booking{
					newPendingBooking(model.NewUserID(), event.ID, newSeat(model.SeatStatusBooked)),
				}
			},
			saveErr:         errors.New("db error"),
			wantErr:         errors.New("db error"),
			wantGetEvent:    1,
			wantGetBookings: 1,
			wantUpdate:      1,
			wantSave:        1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			event := tc.event
			if event == nil && tc.eventErr == nil {
				event = newEvent(model.EventStatusPlanned, testNow.Add(time.Hour))
			}
			if event != nil && !tc.foreign {
				event.OwnerID = ownerID
			}

			var bookings []*model.Booking
			if tc.bookings != nil {
				bookings = tc.bookings(event)
			}

			user := tc.user
			if user == nil && tc.userErr == nil {
				user = &model.User{ID: ownerID, Role: model.RoleOwner}
			}

			userRepo := &fakeUserRepo{user: user, err: tc.userErr}
			eventRepo := &fakeEventRepo{event: event, getErr: tc.eventErr, saveErr: tc.saveErr}
			bookingRepo := &fakeBookingRepo{
				bookings:       bookings,
				getByStatusErr: tc.getByStatusErr,
				updateErr:      tc.updateErr,
			}
			uc := NewCancelUseCase(eventRepo, bookingRepo, userRepo)

			eventID := model.NewEventID()
			if event != nil {
				eventID = event.ID
			}

			err := uc.Execute(context.Background(), CancelInput{OwnerID: ownerID, EventID: eventID, Now: testNow})

			wantError(t, err, tc.wantErr)
			if eventRepo.getCalls != tc.wantGetEvent {
				t.Fatalf("expected %d event GetByID calls, got %d", tc.wantGetEvent, eventRepo.getCalls)
			}
			if bookingRepo.getByStatusCalls != tc.wantGetBookings {
				t.Fatalf("expected %d GetByEventAndStatus calls, got %d", tc.wantGetBookings, bookingRepo.getByStatusCalls)
			}
			if bookingRepo.updateCalls != tc.wantUpdate {
				t.Fatalf("expected %d UpdateWithOutbox calls, got %d", tc.wantUpdate, bookingRepo.updateCalls)
			}
			if eventRepo.saveCalls != tc.wantSave {
				t.Fatalf("expected %d Save calls, got %d", tc.wantSave, eventRepo.saveCalls)
			}
			if tc.wantUpdate == 0 && len(bookingRepo.outboxes) != 0 {
				t.Fatal("outbox must not be created on failure")
			}
		})
	}
}

func assertBookingCancelledOutbox(t *testing.T, outbox *ports.Outbox, booking *model.Booking) {
	t.Helper()

	if outbox == nil {
		t.Fatal("expected outbox event")
	}
	if outbox.EventType != ports.OutboxBookingCancelled {
		t.Fatalf("unexpected outbox type: %s", outbox.EventType)
	}
	if !outbox.CreatedAt.Equal(testNow) {
		t.Fatalf("unexpected outbox created_at: %v", outbox.CreatedAt)
	}

	var payload BookingCancelledPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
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
	if payload.Status != model.BookingStatusCancelled {
		t.Fatalf("unexpected status: %s", payload.Status)
	}
	if !payload.CancelledAt.Equal(testNow) {
		t.Fatalf("unexpected cancelled_at: %v", payload.CancelledAt)
	}
	if len(payload.SeatIDs) != len(booking.Seats) {
		t.Fatalf("unexpected seat_ids: %+v", payload.SeatIDs)
	}
	for i, seat := range booking.Seats {
		if payload.SeatIDs[i] != uuid.UUID(seat.ID).String() {
			t.Fatalf("unexpected seat_ids[%d]: %s", i, payload.SeatIDs[i])
		}
	}
}

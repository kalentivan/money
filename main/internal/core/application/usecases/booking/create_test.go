package booking

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type fakeUserRepo struct {
	user  *model.User
	err   error
	calls int
}

func (f *fakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

type fakeBookingRepo struct {
	activeCount int
	countErr    error
	createErr   error

	countCalls  int
	createCalls int
	created     *model.Booking
	outbox      *ports.Outbox
}

func (f *fakeBookingRepo) CreateWithOutbox(_ context.Context, booking *model.Booking, event *ports.Outbox) error {
	f.createCalls++
	f.created = booking
	f.outbox = event
	return f.createErr
}

func (f *fakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	f.countCalls++
	return f.activeCount, f.countErr
}

func (f *fakeBookingRepo) GetByID(context.Context, model.BookingID) (*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeBookingRepo) UpdateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *fakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *fakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *fakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *fakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *fakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

type fakeEventRepo struct {
	event *model.Event
	err   error
	calls int
}

func (f *fakeEventRepo) GetByID(context.Context, model.EventID) (*model.Event, error) {
	f.calls++
	return f.event, f.err
}

func (f *fakeEventRepo) GetActiveAfter(
	context.Context, time.Time, int, int,
) ([]*model.Event, int, error) {
	return nil, 0, errors.New("not implemented")
}

func (f *fakeEventRepo) GetByOwner(context.Context, model.UserID) ([]*model.Event, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeEventRepo) CreateWithOverlapCheck(context.Context, *model.Event) error {
	return errors.New("not implemented")
}

func (f *fakeEventRepo) MarkAsOccupy(context.Context, []model.SeatID) error {
	return errors.New("not implemented")
}

func (f *fakeEventRepo) Save(context.Context, *model.Event) error {
	return errors.New("not implemented")
}

func testSeat(eventID model.EventID, status model.SeatStatus, price model.Money) *model.Seat {
	return &model.Seat{
		ID:      model.NewSeatID(),
		EventID: eventID,
		Price:   price,
		Status:  status,
	}
}

func testEvent(now time.Time, seats ...*model.Seat) *model.Event {
	event := &model.Event{
		ID:        model.NewEventID(),
		Status:    model.EventStatusPlanned,
		StartTime: now.Add(time.Hour),
		Seats:     seats,
	}
	for _, seat := range seats {
		seat.EventID = event.ID
	}
	return event
}

func newTestUseCase(userRepo *fakeUserRepo, bookingRepo *fakeBookingRepo, eventRepo *fakeEventRepo) *CreateUseCase {
	return NewCreateUseCase(bookingRepo, eventRepo, userRepo)
}

func TestCreateBooking_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	seatOne := testSeat(model.NewEventID(), model.SeatStatusFree, 1000)
	seatTwo := testSeat(seatOne.EventID, model.SeatStatusFree, 2500)
	event := testEvent(now, seatOne, seatTwo)

	userRepo := &fakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &fakeBookingRepo{activeCount: 1}
	eventRepo := &fakeEventRepo{event: event}

	uc := newTestUseCase(userRepo, bookingRepo, eventRepo)
	booking, err := uc.Execute(context.Background(), CreateInput{
		UserID:  userID,
		EventID: event.ID,
		SeatIDs: []model.SeatID{seatOne.ID, seatTwo.ID},
		Now:     now,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if booking == nil {
		t.Fatal("expected booking")
	}
	if booking.UserID != userID || booking.EventID != event.ID {
		t.Fatalf("unexpected booking owner/event: %+v", booking)
	}
	if booking.Status != model.BookingStatusPending {
		t.Fatalf("expected pending status, got %s", booking.Status)
	}
	if booking.TotalPrice != 3500 {
		t.Fatalf("expected total 3500, got %d", booking.TotalPrice)
	}
	if !booking.ExpiresAt.Equal(now.Add(model.DefaultBookingDuration)) {
		t.Fatalf("unexpected expires_at: %v", booking.ExpiresAt)
	}
	if !booking.CreatedAt.Equal(now) {
		t.Fatalf("unexpected created_at: %v", booking.CreatedAt)
	}
	if len(booking.Seats) != 2 || booking.Seats[0].ID != seatOne.ID || booking.Seats[1].ID != seatTwo.ID {
		t.Fatalf("unexpected seats: %+v", booking.Seats)
	}

	if bookingRepo.createCalls != 1 {
		t.Fatalf("expected 1 CreateWithOutbox call, got %d", bookingRepo.createCalls)
	}
	if bookingRepo.created != booking {
		t.Fatal("repository did not receive the created booking")
	}
	if bookingRepo.outbox == nil {
		t.Fatal("expected outbox event")
	}
	if bookingRepo.outbox.EventType != ports.OutboxBookingCreated {
		t.Fatalf("unexpected outbox type: %s", bookingRepo.outbox.EventType)
	}
	if !bookingRepo.outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", bookingRepo.outbox.CreatedAt)
	}

	var payload CreatedPayload
	if err := json.Unmarshal(bookingRepo.outbox.Payload, &payload); err != nil {
		t.Fatalf("invalid payload: %v", err)
	}
	if payload.BookingID == "" || payload.UserID == "" || payload.EventID == "" {
		t.Fatalf("payload misses ids: %+v", payload)
	}
	if len(payload.SeatIDs) != 2 || payload.SeatIDs[0] == "" || payload.SeatIDs[1] == "" {
		t.Fatalf("payload misses seats: %+v", payload)
	}
	if payload.TotalPrice != booking.TotalPrice || payload.Status != booking.Status {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestCreateBooking_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	userID := model.NewUserID()

	tests := []struct {
		name       string
		user       *model.User
		userErr    error
		active     int
		countErr   error
		event      *model.Event
		eventErr   error
		seatIDs    func(*model.Event) []model.SeatID
		createErr  error
		wantErr    error
		wantCreate int
	}{
		{
			name:    "пользователь не найден",
			userErr: model.ErrNotFound,
			wantErr: model.ErrNotFound,
		},
		{
			name:    "не клиент",
			user:    &model.User{ID: userID, Role: model.RoleOwner},
			wantErr: model.ErrForbidden,
		},
		{
			name:     "ошибка подсчёта активных броней",
			user:     &model.User{ID: userID, Role: model.RoleClient},
			countErr: errors.New("db error"),
			wantErr:  errors.New("db error"),
		},
		{
			name:    "превышен лимит активных броней",
			user:    &model.User{ID: userID, Role: model.RoleClient},
			active:  DefaultMaxActiveBookings,
			wantErr: ErrActiveBookingsLimitExceeded,
		},
		{
			name:     "мероприятие не найдено",
			user:     &model.User{ID: userID, Role: model.RoleClient},
			eventErr: model.ErrNotFound,
			wantErr:  model.ErrNotFound,
		},
		{
			name: "мероприятие отменено",
			user: &model.User{ID: userID, Role: model.RoleClient},
			event: &model.Event{
				ID:        model.NewEventID(),
				Status:    model.EventStatusCancelled,
				StartTime: now.Add(time.Hour),
			},
			wantErr: model.ErrNotFound,
		},
		{
			name: "мероприятие завершено",
			user: &model.User{ID: userID, Role: model.RoleClient},
			event: &model.Event{
				ID:        model.NewEventID(),
				Status:    model.EventStatusCompleted,
				StartTime: now.Add(time.Hour),
			},
			wantErr: ErrEventNotAvailable,
		},
		{
			name: "мероприятие уже началось",
			user: &model.User{ID: userID, Role: model.RoleClient},
			event: &model.Event{
				ID:        model.NewEventID(),
				Status:    model.EventStatusPlanned,
				StartTime: now,
			},
			wantErr: model.ErrEventAlreadyStarted,
		},
		{
			name:  "место не относится к мероприятию",
			user:  &model.User{ID: userID, Role: model.RoleClient},
			event: testEvent(now, testSeat(model.NewEventID(), model.SeatStatusFree, 1000)),
			seatIDs: func(*model.Event) []model.SeatID {
				return []model.SeatID{model.NewSeatID()}
			},
			wantErr: model.ErrInvalidValue,
		},
		{
			name:  "место уже занято",
			user:  &model.User{ID: userID, Role: model.RoleClient},
			event: testEvent(now, testSeat(model.NewEventID(), model.SeatStatusBooked, 1000)),
			seatIDs: func(e *model.Event) []model.SeatID {
				return []model.SeatID{e.Seats[0].ID}
			},
			wantErr: model.ErrBookingCannotBeCreated,
		},
		{
			name:  "дублирующиеся места",
			user:  &model.User{ID: userID, Role: model.RoleClient},
			event: testEvent(now, testSeat(model.NewEventID(), model.SeatStatusFree, 1000)),
			seatIDs: func(e *model.Event) []model.SeatID {
				return []model.SeatID{e.Seats[0].ID, e.Seats[0].ID}
			},
			wantErr: model.ErrBookingCannotBeCreated,
		},
		{
			name:  "ошибка создания брони в репозитории",
			user:  &model.User{ID: userID, Role: model.RoleClient},
			event: testEvent(now, testSeat(model.NewEventID(), model.SeatStatusFree, 1000)),
			seatIDs: func(e *model.Event) []model.SeatID {
				return []model.SeatID{e.Seats[0].ID}
			},
			createErr:  errors.New("db error"),
			wantErr:    errors.New("db error"),
			wantCreate: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			event := tc.event
			if event == nil {
				event = &model.Event{}
			}

			seatIDs := tc.seatIDs
			if seatIDs == nil {
				seatIDs = func(e *model.Event) []model.SeatID {
					if len(e.Seats) == 0 {
						return []model.SeatID{model.NewSeatID()}
					}
					return []model.SeatID{e.Seats[0].ID}
				}
			}

			userRepo := &fakeUserRepo{user: tc.user, err: tc.userErr}
			bookingRepo := &fakeBookingRepo{
				activeCount: tc.active,
				countErr:    tc.countErr,
				createErr:   tc.createErr,
			}
			eventRepo := &fakeEventRepo{event: event, err: tc.eventErr}

			uc := newTestUseCase(userRepo, bookingRepo, eventRepo)
			_, err := uc.Execute(context.Background(), CreateInput{
				UserID:  userID,
				EventID: event.ID,
				SeatIDs: seatIDs(event),
				Now:     now,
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

			if bookingRepo.createCalls != tc.wantCreate {
				t.Fatalf("expected %d CreateWithOutbox calls, got %d", tc.wantCreate, bookingRepo.createCalls)
			}
			if tc.wantCreate == 0 && bookingRepo.outbox != nil {
				t.Fatal("outbox must not be created on validation failure")
			}
		})
	}
}

func TestCreateBooking_Execute_EmptySeats(t *testing.T) {
	uc := newTestUseCase(&fakeUserRepo{}, &fakeBookingRepo{}, &fakeEventRepo{})

	_, err := uc.Execute(context.Background(), CreateInput{
		UserID:  model.NewUserID(),
		EventID: model.NewEventID(),
		SeatIDs: nil,
		Now:     time.Now(),
	})
	if !errors.Is(err, model.ErrBookingCannotBeCreated) {
		t.Fatalf("expected booking creation error, got %v", err)
	}
}

func TestCreateBooking_Execute_WithLimit(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	seat := testSeat(model.NewEventID(), model.SeatStatusFree, 1000)
	event := testEvent(now, seat)

	userRepo := &fakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &fakeBookingRepo{activeCount: 1}
	eventRepo := &fakeEventRepo{event: event}

	uc := NewCreateUseCaseWithLimit(bookingRepo, eventRepo, userRepo, 1)
	_, err := uc.Execute(context.Background(), CreateInput{
		UserID:  userID,
		EventID: event.ID,
		SeatIDs: []model.SeatID{seat.ID},
		Now:     now,
	})
	if !errors.Is(err, ErrActiveBookingsLimitExceeded) {
		t.Fatalf("expected limit error, got %v", err)
	}
	if bookingRepo.createCalls != 0 {
		t.Fatalf("booking must not be created, got %d calls", bookingRepo.createCalls)
	}
}

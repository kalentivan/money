package booking

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type refundFakeUserRepo struct {
	user *model.User
	err  error
}

func (f *refundFakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	return f.user, f.err
}

type refundFakeBookingRepo struct {
	booking       *model.Booking
	getErr        error
	updateErr     error
	getCalls      int
	updateCalls   int
	outbox        *ports.Outbox
	tickets       []*model.Ticket
	ticketsErr    error
	confirmErr    error
	confirmCalls  int
	gotMsg        ports.InboxMessage
	savedTickets  []*model.Ticket
	confirmOutbox *ports.Outbox
}

func (f *refundFakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *refundFakeBookingRepo) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.booking != nil && f.booking.ID != id {
		return nil, nil
	}
	return f.booking, nil
}

func (f *refundFakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *refundFakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errors.New("not implemented")
}

func (f *refundFakeBookingRepo) UpdateWithOutbox(_ context.Context, _ *model.Booking, event *ports.Outbox) error {
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	f.outbox = event
	return nil
}

func (f *refundFakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errors.New("not implemented")
}

func (f *refundFakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errors.New("not implemented")
}

func (f *refundFakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return f.tickets, f.ticketsErr
}

func (f *refundFakeBookingRepo) ConfirmRefundWithOutbox(
	_ context.Context,
	msg ports.InboxMessage,
	_ *model.Booking,
	tickets []*model.Ticket,
	event *ports.Outbox,
) error {
	f.confirmCalls++
	if f.confirmErr != nil {
		return f.confirmErr
	}
	f.gotMsg = msg
	f.savedTickets = tickets
	f.confirmOutbox = event
	return nil
}

func (f *refundFakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

func (f *refundFakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errors.New("not implemented")
}

func (f *refundFakeBookingRepo) GetByEventAndStatus(context.Context, model.EventID, model.BookingStatus) ([]*model.Booking, error) {
	return nil, errors.New("not implemented")
}

type refundFakeEventRepo struct {
	event *model.Event
	err   error
}

func (f *refundFakeEventRepo) GetByID(context.Context, model.EventID) (*model.Event, error) {
	return f.event, f.err
}

func (f *refundFakeEventRepo) GetActiveAfter(
	context.Context, time.Time, int, int,
) ([]*model.Event, int, error) {
	return nil, 0, errors.New("not implemented")
}

func (f *refundFakeEventRepo) GetByOwner(context.Context, model.UserID) ([]*model.Event, error) {
	return nil, errors.New("not implemented")
}

func (f *refundFakeEventRepo) CreateWithOverlapCheck(context.Context, *model.Event) error {
	return errors.New("not implemented")
}

func (f *refundFakeEventRepo) MarkAsOccupy(context.Context, []model.SeatID) error {
	return errors.New("not implemented")
}

func (f *refundFakeEventRepo) Save(context.Context, *model.Event) error {
	return errors.New("not implemented")
}

func makePaidTestBooking(userID model.UserID, now time.Time) *model.Booking {
	eventID := model.NewEventID()
	return &model.Booking{
		ID:      model.NewBookingID(),
		UserID:  userID,
		EventID: eventID,
		Seats: []model.Seat{
			{ID: model.NewSeatID(), EventID: eventID, Price: 1000, Status: model.SeatStatusOccupy},
			{ID: model.NewSeatID(), EventID: eventID, Price: 1500, Status: model.SeatStatusOccupy},
		},
		Status:     model.BookingStatusPaid,
		TotalPrice: 2500,
		ExpiresAt:  now.Add(-time.Minute),
		CreatedAt:  now.Add(-time.Hour),
	}
}

func makeValidTickets(booking *model.Booking) []*model.Ticket {
	tickets := make([]*model.Ticket, 0, len(booking.Seats))
	for _, seat := range booking.Seats {
		tickets = append(tickets, &model.Ticket{
			ID:     model.NewTicketID(),
			SeatID: seat.ID,
			Status: model.TicketStatusValid,
		})
	}
	return tickets
}

func TestRefundBooking_Execute_Success(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()
	booking := makePaidTestBooking(userID, now)
	tickets := makeValidTickets(booking)

	userRepo := &refundFakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	bookingRepo := &refundFakeBookingRepo{booking: booking, tickets: tickets}
	eventRepo := &refundFakeEventRepo{event: &model.Event{
		ID:        booking.EventID,
		StartTime: now.Add(2 * time.Hour),
	}}
	uc := NewRefundUseCase(bookingRepo, userRepo, eventRepo)

	got, err := uc.Execute(context.Background(), RefundInput{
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
	if bookingRepo.updateCalls != 1 {
		t.Fatalf("expected 1 update call, got %d", bookingRepo.updateCalls)
	}

	// Запрос возврата не меняет статусы: это происходит только после ответа шлюза.
	if booking.Status != model.BookingStatusPaid {
		t.Fatalf("booking status must stay paid, got %s", booking.Status)
	}
	for _, ticket := range tickets {
		if ticket.Status != model.TicketStatusValid {
			t.Fatalf("ticket status must stay valid, got %s", ticket.Status)
		}
	}

	outbox := bookingRepo.outbox
	if outbox == nil {
		t.Fatal("expected outbox event")
	}
	if outbox.EventType != ports.OutboxBookingRefundRequest {
		t.Fatalf("unexpected outbox type: %s", outbox.EventType)
	}
	if !outbox.CreatedAt.Equal(now) {
		t.Fatalf("unexpected outbox created_at: %v", outbox.CreatedAt)
	}

	var payload RefundPayload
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
	if payload.Reason != RefundReasonClient {
		t.Fatalf("unexpected reason: %s", payload.Reason)
	}
	if payload.Status != model.BookingStatusPaid {
		t.Fatalf("unexpected status: %s", payload.Status)
	}
	if payload.IdempotencyKey != uuid.UUID(booking.ID).String() {
		t.Fatalf("unexpected idempotency_key: %s", payload.IdempotencyKey)
	}
	if !payload.RequestedAt.Equal(now) {
		t.Fatalf("unexpected requested_at: %v", payload.RequestedAt)
	}
	if len(payload.TicketIDs) != len(tickets) {
		t.Fatalf("unexpected ticket_ids: %+v", payload.TicketIDs)
	}
	for i, ticket := range tickets {
		if payload.TicketIDs[i] != uuid.UUID(ticket.ID).String() {
			t.Fatalf("unexpected ticket_ids[%d]: %s", i, payload.TicketIDs[i])
		}
	}
}

func TestRefundBooking_Execute_Validation(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	userID := model.NewUserID()

	clientUser := func() *model.User {
		return &model.User{ID: userID, Role: model.RoleClient}
	}
	paidBooking := func() *model.Booking {
		return makePaidTestBooking(userID, now)
	}
	validEvent := func(booking *model.Booking) *model.Event {
		return &model.Event{ID: booking.EventID, StartTime: now.Add(2 * time.Hour)}
	}

	tests := []struct {
		name            string
		user            *model.User
		userErr         error
		booking         *model.Booking
		bookingErr      error
		tickets         func(*model.Booking) []*model.Ticket
		ticketsErr      error
		event           func(*model.Booking) *model.Event
		eventErr        error
		updateErr       error
		inputUserID     model.UserID
		requestedNow    time.Time
		wantErr         error
		wantUpdateCalls int
	}{
		{
			name:        "пользователь не найден",
			userErr:     model.ErrNotFound,
			inputUserID: userID,
			wantErr:     model.ErrNotFound,
		},
		{
			name:        "организатор не может вернуть бронь",
			user:        &model.User{ID: userID, Role: model.RoleOwner},
			inputUserID: userID,
			wantErr:     model.ErrForbidden,
		},
		{
			name:        "бронь не найдена",
			user:        clientUser(),
			inputUserID: userID,
			wantErr:     model.ErrNotFound,
		},
		{
			name:        "чужая бронь не раскрывается",
			user:        clientUser(),
			booking:     paidBooking(),
			inputUserID: model.NewUserID(),
			wantErr:     model.ErrNotFound,
		},
		{
			name: "вернуть можно только оплаченную бронь",
			user: clientUser(),
			booking: func() *model.Booking {
				b := paidBooking()
				b.Status = model.BookingStatusPending
				return b
			}(),
			inputUserID: userID,
			wantErr:     model.ErrBookingNotRefundable,
		},
		{
			name:    "билетов нет — расхождение данных",
			user:    clientUser(),
			booking: paidBooking(),
			tickets: func(*model.Booking) []*model.Ticket {
				return nil
			},
			inputUserID: userID,
			wantErr:     model.ErrBookingNotRefundable,
		},
		{
			name:    "билетов меньше, чем мест",
			user:    clientUser(),
			booking: paidBooking(),
			tickets: func(b *model.Booking) []*model.Ticket {
				return makeValidTickets(b)[:1]
			},
			inputUserID: userID,
			wantErr:     model.ErrBookingNotRefundable,
		},
		{
			name:        "ошибка загрузки билетов",
			user:        clientUser(),
			booking:     paidBooking(),
			ticketsErr:  errors.New("db error"),
			inputUserID: userID,
			wantErr:     errors.New("db error"),
		},
		{
			name:    "мероприятие не найдено",
			user:    clientUser(),
			booking: paidBooking(),
			event: func(*model.Booking) *model.Event {
				return nil
			},
			inputUserID: userID,
			wantErr:     model.ErrNotFound,
		},
		{
			name:        "ошибка загрузки мероприятия",
			user:        clientUser(),
			booking:     paidBooking(),
			eventErr:    errors.New("db error"),
			inputUserID: userID,
			wantErr:     errors.New("db error"),
		},
		{
			name:    "использованный билет вернуть нельзя",
			user:    clientUser(),
			booking: paidBooking(),
			tickets: func(b *model.Booking) []*model.Ticket {
				tickets := makeValidTickets(b)
				tickets[0].Status = model.TicketStatusUsed
				return tickets
			},
			inputUserID: userID,
			wantErr:     model.ErrTicketCannotBeRefund,
		},
		{
			name:         "поздний возврат",
			user:         clientUser(),
			booking:      paidBooking(),
			inputUserID:  userID,
			requestedNow: now.Add(1*time.Hour + 30*time.Minute),
			wantErr:      model.ErrTicketCannotBeRefund,
		},
		{
			name:            "ошибка сохранения",
			user:            clientUser(),
			booking:         paidBooking(),
			updateErr:       errors.New("db error"),
			inputUserID:     userID,
			wantErr:         errors.New("db error"),
			wantUpdateCalls: 1,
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

			var event *model.Event
			if booking != nil {
				if tc.event != nil {
					event = tc.event(booking)
				} else {
					event = validEvent(booking)
				}
			}

			userRepo := &refundFakeUserRepo{user: tc.user, err: tc.userErr}
			bookingRepo := &refundFakeBookingRepo{
				booking:    booking,
				getErr:     tc.bookingErr,
				updateErr:  tc.updateErr,
				tickets:    tickets,
				ticketsErr: tc.ticketsErr,
			}
			eventRepo := &refundFakeEventRepo{event: event, err: tc.eventErr}
			uc := NewRefundUseCase(bookingRepo, userRepo, eventRepo)

			requestedNow := now
			if !tc.requestedNow.IsZero() {
				requestedNow = tc.requestedNow
			}

			bookingID := model.NewBookingID()
			if booking != nil {
				bookingID = booking.ID
			}

			got, err := uc.Execute(context.Background(), RefundInput{
				UserID:    tc.inputUserID,
				BookingID: bookingID,
				Now:       requestedNow,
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
			if bookingRepo.updateCalls != tc.wantUpdateCalls {
				t.Fatalf("expected %d UpdateWithOutbox calls, got %d", tc.wantUpdateCalls, bookingRepo.updateCalls)
			}
			if tc.wantUpdateCalls == 0 && bookingRepo.outbox != nil {
				t.Fatal("outbox must not be created on validation failure")
			}
		})
	}
}

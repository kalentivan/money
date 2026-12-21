package event

import (
	"context"
	"errors"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

var errNotImplemented = errors.New("not implemented")

// fakeUserRepo — тестовый UserRepository.
type fakeUserRepo struct {
	user  *model.User
	err   error
	calls int
}

func (f *fakeUserRepo) GetByID(context.Context, model.UserID) (*model.User, error) {
	f.calls++
	return f.user, f.err
}

// fakeEventRepo — тестовый EventRepository.
type fakeEventRepo struct {
	event    *model.Event
	getErr   error
	getCalls int
	getID    model.EventID

	created     *model.Event
	createErr   error
	createCalls int

	saved     *model.Event
	saveErr   error
	saveCalls int

	activeEvents []*model.Event
	activeTotal  int
	activeErr    error
	activeCalls  int
	activeAfter  time.Time
	activeLimit  int
	activeOffset int
}

func (f *fakeEventRepo) GetByID(_ context.Context, id model.EventID) (*model.Event, error) {
	f.getCalls++
	f.getID = id
	return f.event, f.getErr
}

func (f *fakeEventRepo) GetActiveAfter(
	_ context.Context, after time.Time, limit, offset int,
) ([]*model.Event, int, error) {
	f.activeCalls++
	f.activeAfter = after
	f.activeLimit = limit
	f.activeOffset = offset
	if f.activeErr != nil {
		return nil, 0, f.activeErr
	}
	return f.activeEvents, f.activeTotal, nil
}

func (f *fakeEventRepo) GetByOwner(context.Context, model.UserID) ([]*model.Event, error) {
	return nil, errNotImplemented
}

func (f *fakeEventRepo) CreateWithOverlapCheck(_ context.Context, event *model.Event) error {
	f.createCalls++
	if f.createErr != nil {
		return f.createErr
	}
	f.created = event
	return nil
}

func (f *fakeEventRepo) MarkAsOccupy(context.Context, []model.SeatID) error {
	return errNotImplemented
}

func (f *fakeEventRepo) Save(_ context.Context, event *model.Event) error {
	f.saveCalls++
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = event
	return nil
}

// fakeBookingRepo — тестовый BookingRepository.
type fakeBookingRepo struct {
	bookings       []*model.Booking
	getByStatusErr error

	getByStatusCalls int
	gotEventID       model.EventID
	gotStatus        model.BookingStatus

	updateErr   error
	updateCalls int
	updated     []*model.Booking
	outboxes    []*ports.Outbox
}

func (f *fakeBookingRepo) CreateWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errNotImplemented
}

func (f *fakeBookingRepo) GetByID(context.Context, model.BookingID) (*model.Booking, error) {
	return nil, errNotImplemented
}

func (f *fakeBookingRepo) GetByUser(context.Context, model.UserID) ([]*model.Booking, error) {
	return nil, errNotImplemented
}

func (f *fakeBookingRepo) CountActiveByUser(context.Context, model.UserID) (int, error) {
	return 0, errNotImplemented
}

func (f *fakeBookingRepo) UpdateWithOutbox(_ context.Context, booking *model.Booking, event *ports.Outbox) error {
	f.updateCalls++
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updated = append(f.updated, booking)
	f.outboxes = append(f.outboxes, event)
	return nil
}

func (f *fakeBookingRepo) CancelWithOutbox(context.Context, *model.Booking, *ports.Outbox) error {
	return errNotImplemented
}

func (f *fakeBookingRepo) SavePaymentResultWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errNotImplemented
}

func (f *fakeBookingRepo) GetTicketsByBookingID(context.Context, model.BookingID) ([]*model.Ticket, error) {
	return nil, errNotImplemented
}

func (f *fakeBookingRepo) ConfirmRefundWithOutbox(
	context.Context,
	ports.InboxMessage,
	*model.Booking,
	[]*model.Ticket,
	*ports.Outbox,
) error {
	return errNotImplemented
}

func (f *fakeBookingRepo) GetExpiredPendingBookings(context.Context, time.Time, int) ([]*model.Booking, error) {
	return nil, errNotImplemented
}

func (f *fakeBookingRepo) Release(context.Context, model.BookingID) error {
	return errNotImplemented
}

func (f *fakeBookingRepo) GetByEventAndStatus(
	_ context.Context,
	eventID model.EventID,
	status model.BookingStatus,
) ([]*model.Booking, error) {
	f.getByStatusCalls++
	f.gotEventID = eventID
	f.gotStatus = status
	return f.bookings, f.getByStatusErr
}

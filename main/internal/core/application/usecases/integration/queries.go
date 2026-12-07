package integration

import (
	"context"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"time"
)

type Queries struct {
	Bookings ports.BookingRepository
	Events   ports.EventRepository
	Users    ports.UserRepository
	Payments ports.PaymentRepository
}

func (u *Queries) User(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return u.Users.GetByID(ctx, model.UserID(id))
}
func (u *Queries) EventsList(ctx context.Context) ([]*model.Event, error) {
	return u.Events.GetActiveAfter(ctx, time.Now())
}
func (u *Queries) Owned(ctx context.Context, user, id uuid.UUID) (*model.Booking, error) {
	b, e := u.Bookings.GetByID(ctx, model.BookingID(id))
	if e != nil {
		return nil, e
	}
	if b == nil || b.UserID != model.UserID(user) {
		return nil, model.ErrNotFound
	}
	return b, nil
}
func (u *Queries) List(ctx context.Context, user uuid.UUID) ([]*model.Booking, error) {
	if _, e := u.User(ctx, user); e != nil {
		return nil, e
	}
	return u.Bookings.GetByUser(ctx, model.UserID(user))
}
func (u *Queries) Tickets(ctx context.Context, user, id uuid.UUID) ([]*model.Ticket, error) {
	if _, e := u.Owned(ctx, user, id); e != nil {
		return nil, e
	}
	return u.Bookings.GetTicketsByBookingID(ctx, model.BookingID(id))
}
func (u *Queries) Payment(ctx context.Context, user, id uuid.UUID) (*ports.Payment, error) {
	if _, e := u.Owned(ctx, user, id); e != nil {
		return nil, e
	}
	return u.Payments.GetPayment(ctx, model.BookingID(id))
}

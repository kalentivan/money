package booking

import (
	"context"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// Account loads booking history for an authenticated client.
type Account struct {
	bookings ports.BookingRepository
	users    ports.UserRepository
}

func NewAccount(bookings ports.BookingRepository, users ports.UserRepository) *Account {
	return &Account{bookings: bookings, users: users}
}

func (a *Account) List(ctx context.Context, userID model.UserID) ([]*model.Booking, error) {
	user, err := a.users.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, model.ErrNotFound
	}
	if user.Role != model.RoleClient {
		return nil, model.ErrForbidden
	}
	return a.bookings.GetByUser(ctx, userID)
}

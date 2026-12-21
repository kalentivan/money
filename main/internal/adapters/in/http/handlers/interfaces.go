// Package handlers содержит HTTP-хендлеры адаптера. Хендлеры зависят от узких
// интерфейсов usecases и не содержат бизнес-правил.
package handlers

import (
	"context"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type EventCreator interface {
	Execute(ctx context.Context, in event.CreateInput) (model.EventID, error)
}

type EventForCustomer interface {
	Execute(ctx context.Context, in event.GetForCustomerInput) (*model.Event, error)
}

type EventForOwner interface {
	Execute(ctx context.Context, in event.GetForOwnerInput) (*model.Event, error)
}

type EventCanceller interface {
	Execute(ctx context.Context, in event.CancelInput) error
}

type AfishaLister interface {
	Execute(ctx context.Context, in event.GetAfishaInput) (*event.GetAfishaResult, error)
}

type BookingCreator interface {
	Execute(ctx context.Context, in booking.CreateInput) (*model.Booking, error)
}

type BookingPayer interface {
	Execute(ctx context.Context, in booking.PayInput) (*model.Booking, error)
}

type BookingCanceller interface {
	Execute(ctx context.Context, in booking.CancelInput) (*model.Booking, error)
}

type BookingRefunder interface {
	Execute(ctx context.Context, in booking.RefundInput) (*model.Booking, error)
}

type PromoApplier interface {
	Execute(ctx context.Context, in booking.ApplyPromoCodeInput) (*model.Booking, error)
}

// Events объединяет хендлеры сценариев мероприятий.
type Events struct {
	Creator      EventCreator
	AfishaLister AfishaLister
	ForCustomer  EventForCustomer
	ForOwner     EventForOwner
	Canceller    EventCanceller
}

// Bookings объединяет хендлеры сценариев бронирования.
type Bookings struct {
	RefundSimulated bool
	Checkout        interface {
		CreateInvoice(context.Context, model.BookingID, time.Time) (ports.Invoice, error)
	}
	Account interface {
		List(context.Context, model.UserID) ([]*model.Booking, error)
	}
	Creator      BookingCreator
	Payer        BookingPayer
	Canceller    BookingCanceller
	Refunder     BookingRefunder
	PromoApplier PromoApplier
}

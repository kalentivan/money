package ports

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

var (
	// ErrInvoiceCreating also covers an unknown provider outcome. Reconcile the
	// reserved attempt instead of issuing a second non-idempotent request.
	ErrInvoiceCreating = errors.New("invoice creation is pending or uncertain")
	ErrPaymentMismatch = errors.New("payment identity, amount or currency mismatch")
)

// Invoice links a booking's server-calculated price to a provider invoice.
// A zero PaymentID denotes an attempt reserved before the external HTTP call.
type Invoice struct {
	BookingID model.BookingID
	PaymentID uuid.UUID
	Amount    model.Money
	Currency  string
	PageURL   string
}

type InvoiceGateway interface {
	CreateInvoice(context.Context, Invoice) (Invoice, error)
}

// InvoiceRepository keeps one attempt per booking. Reserve must be atomic;
// Save must preserve the booking, price, currency and an already assigned ID.
type InvoiceRepository interface {
	GetByBooking(context.Context, model.BookingID) (Invoice, error)
	GetByPayment(context.Context, uuid.UUID) (Invoice, error)
	Reserve(context.Context, Invoice) (bool, error)
	Save(context.Context, Invoice) error
}

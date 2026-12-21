package ports

import (
	"context"
	"errors"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

var (
	// ErrInvoiceCreating also covers an unknown provider outcome. Reconcile the
	// reserved attempt instead of issuing a second non-idempotent request.
	ErrInvoiceCreating = errors.New("invoice creation is pending or uncertain")
	// ErrInvoiceNotSent guarantees the provider could not have created an invoice.
	ErrInvoiceNotSent  = errors.New("invoice request did not reach provider")
	ErrPaymentMismatch = errors.New("payment identity, amount or currency mismatch")
)

type correlationIDKey struct{}

func WithPaymentCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationIDKey{}, id)
}

func PaymentCorrelationID(ctx context.Context) string {
	id, _ := ctx.Value(correlationIDKey{}).(string)
	return id
}

var ErrInvalidPaymentSignature = errors.New("invalid payment webhook signature")

type PaidNotification struct {
	PaymentID uuid.UUID
	BookingID model.BookingID
	Amount    model.Money
	Currency  string
}

// Invoice links a booking's server-calculated price to a provider invoice.
// A zero PaymentID denotes an attempt reserved before the external HTTP call.
type Invoice struct {
	BookingID model.BookingID
	PaymentID uuid.UUID
	Amount    model.Money
	Currency  string
	PageURL   string
}

// InvoiceGateway can report ErrInvoiceNotSent only before the request can
// reach the provider. Other failures may have created an external invoice.
type InvoiceGateway interface {
	CreateInvoice(context.Context, Invoice) (Invoice, error)
}

// InvoiceRepository keeps one attempt per booking. Reserve must be atomic;
// Save must preserve the booking, price, currency and an already assigned ID.
type InvoiceRepository interface {
	GetByBooking(context.Context, model.BookingID) (Invoice, error)
	GetByPayment(context.Context, uuid.UUID) (Invoice, error)
	Reserve(context.Context, Invoice) (bool, error)
	// Release removes the caller's pending reservation after a confirmed pre-send failure.
	Release(context.Context, Invoice) error
	Save(context.Context, Invoice) error
}

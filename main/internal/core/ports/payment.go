package ports

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

var ErrInvoiceCreating = errors.New("invoice creation is pending or uncertain; reconcile instead of creating another invoice")
var ErrPaymentMismatch = errors.New("payment identity, amount or currency mismatch")

type Invoice struct {
	BookingID         model.BookingID
	PaymentID         uuid.UUID
	Amount            model.Money
	Currency, PageURL string
}
type InvoiceGateway interface {
	CreateInvoice(context.Context, Invoice) (Invoice, error)
}
type InvoiceRepository interface {
	GetByBooking(context.Context, model.BookingID) (Invoice, error)
	GetByPayment(context.Context, uuid.UUID) (Invoice, error)
	Reserve(context.Context, Invoice) (bool, error)
	Save(context.Context, Invoice) error
}

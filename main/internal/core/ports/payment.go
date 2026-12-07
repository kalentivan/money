package ports

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"time"
)

var ErrConflict = errors.New("concurrent state change")
var ErrPaymentMismatch = errors.New("payment identity, amount or currency mismatch")

type Payment struct {
	ID         uuid.UUID   `json:"id"`
	BookingID  uuid.UUID   `json:"booking_id"`
	ExternalID uuid.UUID   `json:"external_id"`
	Amount     model.Money `json:"amount"`
	Currency   string      `json:"currency"`
	Status     string      `json:"status"`
	PageURL    string      `json:"page_url,omitempty"`
}
type GatewayInvoice struct {
	RefundID                  string
	Reference                 string
	ID                        uuid.UUID
	Amount                    model.Money
	Currency, PageURL, Status string
}
type Gateway interface {
	Create(context.Context, Payment) (GatewayInvoice, error)
	Refund(context.Context, Payment) (string, error)
	Get(context.Context, uuid.UUID) (GatewayInvoice, error)
}
type PaymentNotice struct {
	PaymentID uuid.UUID   `json:"payment_id"`
	BookingID uuid.UUID   `json:"booking_id"`
	Amount    model.Money `json:"amount"`
	Currency  string      `json:"currency"`
	Status    string      `json:"status"`
	RefundID  string      `json:"refund_id,omitempty"`
}
type PaymentRepository interface {
	GetPayment(context.Context, model.BookingID) (*Payment, error)
	PreparePayment(context.Context, model.BookingID) (*Payment, error)
	SaveInvoice(context.Context, Payment, GatewayInvoice) error
	AcceptNotice(context.Context, PaymentNotice) error
	RecordFailure(context.Context, uuid.UUID) error
	CompleteRequest(context.Context, InboxMessage, *Outbox) error
}
type OutboxRepository interface {
	// Deliver locks one pending row until publication is confirmed and committed.
	Deliver(context.Context, func(context.Context, *Outbox) error) (bool, error)
}
type Health interface{ Check(context.Context) error }
type ExpiryRepository interface {
	Expire(context.Context, time.Time, int) error
}

type PaymentRecovery interface {
	RecoveryPayments(context.Context) ([]Payment, error)
}

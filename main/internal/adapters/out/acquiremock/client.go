package acquiremock

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"gitlab.nordclan/multistack-go/graduation-work-4/payments"
)

type Config = payments.Config

type Gateway struct {
	client *payments.Client
	secret string
}

func New(cfg Config, secret string) (*Gateway, error) {
	if secret == "" {
		return nil, errors.New("missing MAIN_PAYMENT_WEBHOOK_SECRET")
	}
	client, err := payments.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &Gateway{client: client, secret: secret}, nil
}

func (g *Gateway) CreateInvoice(ctx context.Context, invoice ports.Invoice) (ports.Invoice, error) {
	created, err := g.client.CreateInvoice(payments.WithCorrelationID(ctx, ports.PaymentCorrelationID(ctx)), uuid.UUID(invoice.BookingID), int64(invoice.Amount))
	if errors.Is(err, payments.ErrInvoiceNotSent) || errors.Is(err, payments.ErrInvalidInvoice) {
		return invoice, fmt.Errorf("%w: %w", ports.ErrInvoiceNotSent, err)
	}
	if err != nil {
		return invoice, err
	}
	invoice.PaymentID = created.PaymentID
	invoice.PageURL = created.CheckoutURL
	return invoice, nil
}

func (g *Gateway) ReadPaidWebhook(r *http.Request) (ports.PaidNotification, error) {
	paid, err := payments.ReadPaidWebhook(r, g.secret)
	if errors.Is(err, payments.ErrInvalidSignature) {
		return ports.PaidNotification{}, ports.ErrInvalidPaymentSignature
	}
	if err != nil {
		return ports.PaidNotification{}, err
	}
	return ports.PaidNotification{PaymentID: paid.PaymentID, BookingID: model.BookingID(paid.BookingID), Amount: model.Money(paid.Amount), Currency: paid.Currency}, nil
}

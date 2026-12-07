package payment

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"time"
)

// Service is called by the existing booking.pay.request consumer, after PayUseCase
// has checked the owner. It does not expose a second booking/payment HTTP API.
type Service struct {
	Bookings ports.BookingRepository
	Invoices ports.InvoiceRepository
	Gateway  ports.InvoiceGateway
	Currency string
}

func (s *Service) CreateInvoice(ctx context.Context, id model.BookingID, now time.Time) (ports.Invoice, error) {
	if now.IsZero() {
		now = time.Now()
	}
	if s.Currency == "" {
		return ports.Invoice{}, ports.ErrPaymentMismatch
	}
	existing, e := s.Invoices.GetByBooking(ctx, id)
	if e == nil {
		if existing.PaymentID == uuid.Nil {
			return existing, ports.ErrInvoiceCreating
		}
		return existing, nil
	}
	if !errors.Is(e, model.ErrNotFound) {
		return ports.Invoice{}, e
	}
	b, e := s.Bookings.GetByID(ctx, id)
	if e != nil {
		return ports.Invoice{}, e
	}
	if b == nil {
		return ports.Invoice{}, model.ErrNotFound
	}
	if b.Status != model.BookingStatusPending {
		return ports.Invoice{}, model.ErrBookingPay
	}
	if !now.Before(b.ExpiresAt) {
		return ports.Invoice{}, model.ErrBookingExpired
	}
	if b.TotalPrice <= 0 {
		return ports.Invoice{}, ports.ErrPaymentMismatch
	}
	i := ports.Invoice{BookingID: id, Amount: b.TotalPrice, Currency: s.Currency}
	reserved, e := s.Invoices.Reserve(ctx, i)
	if e != nil {
		return i, e
	}
	if !reserved {
		return s.existing(ctx, id)
	}
	// The upstream API has no idempotent create. Retain the reservation on any
	// uncertain HTTP/DB error so a retry cannot silently create a second invoice.
	created, e := s.Gateway.CreateInvoice(ctx, i)
	if e != nil {
		return i, e
	}
	if created.BookingID != i.BookingID || created.Amount != i.Amount || created.Currency != i.Currency || created.PaymentID == uuid.Nil {
		return i, ports.ErrPaymentMismatch
	}
	if e = s.Invoices.Save(ctx, created); e != nil {
		return i, e
	}
	return created, nil
}
func (s *Service) existing(ctx context.Context, id model.BookingID) (ports.Invoice, error) {
	i, e := s.Invoices.GetByBooking(ctx, id)
	if e == nil && i.PaymentID == uuid.Nil {
		e = ports.ErrInvoiceCreating
	}
	return i, e
}
func (s *Service) Verify(ctx context.Context, paymentID uuid.UUID, bookingID model.BookingID, amount model.Money, currency string) (ports.Invoice, error) {
	i, e := s.Invoices.GetByPayment(ctx, paymentID)
	if e != nil {
		return i, e
	}
	// Upstream AcquireMock omits currency; its configured single currency is part
	// of the provider contract. A supplied currency must still match exactly.
	if i.PaymentID != paymentID || i.BookingID != bookingID || i.Amount != amount || i.Currency != s.Currency || (currency != "" && currency != i.Currency) {
		return i, ports.ErrPaymentMismatch
	}
	b, e := s.Bookings.GetByID(ctx, bookingID)
	if e != nil {
		return i, e
	}
	if b == nil || b.TotalPrice != i.Amount {
		return i, ports.ErrPaymentMismatch
	}
	return i, nil
}

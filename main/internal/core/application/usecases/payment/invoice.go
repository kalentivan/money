package payment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// BookingReader is the part of BookingRepository needed by this service.
type BookingReader interface {
	GetByID(context.Context, model.BookingID) (*model.Booking, error)
}

// Service handles trusted booking.pay.request events after PayUseCase has
// authorized the owner. It does not expose another booking/payment HTTP API.
type Service struct {
	bookings BookingReader
	invoices ports.InvoiceRepository
	gateway  ports.InvoiceGateway
	currency string
}

func NewService(bookings BookingReader, invoices ports.InvoiceRepository, gateway ports.InvoiceGateway, currency string) (*Service, error) {
	if bookings == nil || invoices == nil || gateway == nil {
		return nil, errors.New("payment service: bookings, invoices and gateway are required")
	}
	if currency == "" || strings.TrimSpace(currency) != currency {
		return nil, errors.New("payment service: a non-empty currency without surrounding whitespace is required")
	}
	return &Service{bookings: bookings, invoices: invoices, gateway: gateway, currency: currency}, nil
}

// CreateInvoice reserves one durable attempt before contacting the provider.
// On an uncertain save error it returns the provider invoice alongside the error
// so its external ID is available for reconciliation.
func (s *Service) CreateInvoice(ctx context.Context, bookingID model.BookingID, now time.Time) (ports.Invoice, error) {
	if now.IsZero() {
		now = time.Now()
	}
	booking, err := s.bookings.GetByID(ctx, bookingID)
	if err != nil {
		return ports.Invoice{}, fmt.Errorf("load booking for payment: %w", err)
	}
	if booking == nil {
		return ports.Invoice{}, model.ErrNotFound
	}
	if booking.Status != model.BookingStatusPending {
		return ports.Invoice{}, model.ErrBookingPay
	}
	if !now.Before(booking.ExpiresAt) {
		return ports.Invoice{}, model.ErrBookingExpired
	}
	if booking.TotalPrice <= 0 {
		return ports.Invoice{}, fmt.Errorf("non-positive booking price: %w", ports.ErrPaymentMismatch)
	}

	expected := ports.Invoice{BookingID: bookingID, Amount: booking.TotalPrice, Currency: s.currency}
	existing, err := s.invoices.GetByBooking(ctx, bookingID)
	if err == nil {
		return readyInvoice(existing, expected)
	}
	if !errors.Is(err, model.ErrNotFound) {
		return ports.Invoice{}, fmt.Errorf("find booking invoice: %w", err)
	}
	reserved, err := s.invoices.Reserve(ctx, expected)
	if err != nil {
		return expected, fmt.Errorf("reserve invoice attempt: %w", err)
	}
	if !reserved {
		existing, err := s.invoices.GetByBooking(ctx, bookingID)
		if errors.Is(err, model.ErrNotFound) {
			return expected, fmt.Errorf("concurrent invoice reservation was released: %w", ports.ErrInvoiceNotSent)
		}
		if err != nil {
			return expected, fmt.Errorf("load concurrent invoice attempt: %w", err)
		}
		return readyInvoice(existing, expected)
	}

	created, err := s.gateway.CreateInvoice(ctx, expected)
	if errors.Is(err, ports.ErrInvoiceNotSent) {
		// A cancelled HTTP request may still need to release its reservation.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if releaseErr := s.invoices.Release(releaseCtx, expected); releaseErr != nil {
			return expected, fmt.Errorf("%w: release invoice after %v: %w", ports.ErrInvoiceCreating, err, releaseErr)
		}
		return expected, fmt.Errorf("request provider invoice: %w", err)
	}
	if err != nil {
		return expected, fmt.Errorf("%w: request provider invoice: %w", ports.ErrInvoiceCreating, err)
	}
	if created.PaymentID == uuid.Nil() {
		return expected, fmt.Errorf("provider invoice has no payment ID: %w", ports.ErrPaymentMismatch)
	}
	if _, err := readyInvoice(created, expected); err != nil {
		return expected, fmt.Errorf("invalid provider invoice: %w", err)
	}
	if err := s.invoices.Save(ctx, created); err != nil {
		return created, fmt.Errorf("%w: save provider invoice %s for booking %s: %w", ports.ErrInvoiceCreating, created.PaymentID, uuid.UUID(created.BookingID), err)
	}
	return created, nil
}

func validateInvoiceMatches(invoice, expected ports.Invoice) error {
	if invoice.BookingID != expected.BookingID || invoice.Amount != expected.Amount || invoice.Currency != expected.Currency {
		return ports.ErrPaymentMismatch
	}
	return nil
}

func readyInvoice(invoice, expected ports.Invoice) (ports.Invoice, error) {
	if err := validateInvoiceMatches(invoice, expected); err != nil {
		return invoice, fmt.Errorf("invoice differs from booking: %w", err)
	}
	if invoice.PaymentID == uuid.Nil() {
		return invoice, ports.ErrInvoiceCreating
	}
	if invoice.PageURL == "" {
		return invoice, fmt.Errorf("provider invoice has no checkout URL: %w", ports.ErrPaymentMismatch)
	}
	return invoice, nil
}

func (s *Service) Verify(ctx context.Context, paymentID uuid.UUID, bookingID model.BookingID, amount model.Money, currency string) (ports.Invoice, error) {
	invoice, err := s.invoices.GetByPayment(ctx, paymentID)
	if err != nil {
		return ports.Invoice{}, fmt.Errorf("find provider invoice: %w", err)
	}
	// Upstream omits currency; its configured single currency is part of the
	// provider contract. A supplied currency must still match exactly.
	expected := ports.Invoice{BookingID: bookingID, Amount: amount, Currency: s.currency}
	if paymentID == uuid.Nil() || invoice.PaymentID != paymentID || (currency != "" && currency != expected.Currency) {
		return invoice, ports.ErrPaymentMismatch
	}
	if err := validateInvoiceMatches(invoice, expected); err != nil {
		return invoice, err
	}
	booking, err := s.bookings.GetByID(ctx, bookingID)
	if err != nil {
		return invoice, fmt.Errorf("load booking for payment confirmation: %w", err)
	}
	if booking == nil || booking.TotalPrice != invoice.Amount {
		return invoice, fmt.Errorf("current booking price differs from invoice: %w", ports.ErrPaymentMismatch)
	}
	return invoice, nil
}

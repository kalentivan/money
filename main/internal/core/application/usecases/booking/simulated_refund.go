package booking

import (
	"context"
	"fmt"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// SimulatedRefund applies the booking-side effects of a refund for local AcquireMock tests.
// It does not submit a request to an external payment provider.
type SimulatedRefund struct {
	checker   refundChecker
	invoices  refundInvoiceReader
	confirmer refundConfirmer
}

type refundChecker interface {
	Check(context.Context, RefundInput) (*model.Booking, error)
}

type refundInvoiceReader interface {
	GetByBooking(context.Context, model.BookingID) (ports.Invoice, error)
}

type refundConfirmer interface {
	Execute(context.Context, ConfirmRefundInput) (*model.Booking, error)
}

func NewSimulatedRefund(checker refundChecker, invoices refundInvoiceReader, confirmer refundConfirmer) *SimulatedRefund {
	return &SimulatedRefund{checker: checker, invoices: invoices, confirmer: confirmer}
}

func (s *SimulatedRefund) Execute(ctx context.Context, in RefundInput) (*model.Booking, error) {
	booking, err := s.checker.Check(ctx, in)
	if err != nil {
		return nil, err
	}
	invoice, err := s.invoices.GetByBooking(ctx, booking.ID)
	if err != nil {
		return nil, fmt.Errorf("load test invoice for refund: %w", err)
	}
	if invoice.PaymentID == uuid.Nil() || invoice.Amount != booking.TotalPrice {
		return nil, model.ErrBookingNotRefundable
	}
	return s.confirmer.Execute(ctx, ConfirmRefundInput{
		BookingID: booking.ID, Amount: invoice.Amount,
		RefundID: "simulated-" + invoice.PaymentID.String(), MessageID: invoice.PaymentID,
		RefundedAt: in.Now,
	})
}

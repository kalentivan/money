package inhttp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type InvoiceVerifier interface {
	Verify(context.Context, uuid.UUID, model.BookingID, model.Money, string) (ports.Invoice, error)
}

type PaymentConfirmer interface {
	Execute(context.Context, booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error)
}

func NewPaymentWebhook(read func(*http.Request) (ports.PaidNotification, error), verifier InvoiceVerifier, confirmer PaymentConfirmer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		paid, err := read(r)
		if errors.Is(err, ports.ErrInvalidPaymentSignature) {
			http.Error(w, "invalid payment signature", http.StatusForbidden)
			return
		}
		if err != nil {
			http.Error(w, "invalid payment notification", http.StatusBadRequest)
			return
		}
		if _, err := verifier.Verify(r.Context(), paid.PaymentID, paid.BookingID, paid.Amount, paid.Currency); err != nil {
			if errors.Is(err, ports.ErrPaymentMismatch) {
				http.Error(w, "payment mismatch", http.StatusBadRequest)
				return
			}
			slog.ErrorContext(r.Context(), "verify payment", "payment_id", paid.PaymentID, "error", err)
			http.Error(w, "payment verification unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _, err = confirmer.Execute(r.Context(), booking.ConfirmPaymentInput{BookingID: paid.BookingID, MessageID: paid.PaymentID})
		if err != nil && !errors.Is(err, ports.ErrAlreadyProcessed) && !errors.Is(err, model.ErrBookingAlreadyPaid) {
			slog.ErrorContext(r.Context(), "confirm payment", "payment_id", paid.PaymentID, "error", err)
			http.Error(w, "payment confirmation unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

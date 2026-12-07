package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// InvoiceRepository owns payment metadata, not bookings, seats or tickets.
type InvoiceRepository struct{ DB *sql.DB }

const invoiceColumns = `booking_id, payment_id::text, amount, currency, page_url`

func scanInvoice(row *sql.Row) (ports.Invoice, error) {
	var invoice ports.Invoice
	var bookingID uuid.UUID
	var paymentID, pageURL sql.NullString
	if err := row.Scan(&bookingID, &paymentID, &invoice.Amount, &invoice.Currency, &pageURL); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return invoice, model.ErrNotFound
		}
		return invoice, err
	}
	invoice.BookingID = model.BookingID(bookingID)
	if paymentID.Valid {
		parsedID, err := uuid.Parse(paymentID.String)
		if err != nil {
			return ports.Invoice{}, fmt.Errorf("decode stored provider payment ID: %w", err)
		}
		invoice.PaymentID = parsedID
	}
	invoice.PageURL = pageURL.String
	return invoice, nil
}

func (r *InvoiceRepository) GetByBooking(ctx context.Context, bookingID model.BookingID) (ports.Invoice, error) {
	invoice, err := scanInvoice(r.DB.QueryRowContext(ctx, `SELECT `+invoiceColumns+` FROM payment_invoices WHERE booking_id = $1`, uuid.UUID(bookingID)))
	if err != nil {
		return invoice, fmt.Errorf("get invoice by booking: %w", err)
	}
	return invoice, nil
}

func (r *InvoiceRepository) GetByPayment(ctx context.Context, paymentID uuid.UUID) (ports.Invoice, error) {
	invoice, err := scanInvoice(r.DB.QueryRowContext(ctx, `SELECT `+invoiceColumns+` FROM payment_invoices WHERE payment_id = $1`, paymentID))
	if err != nil {
		return invoice, fmt.Errorf("get invoice by payment: %w", err)
	}
	return invoice, nil
}

func (r *InvoiceRepository) Reserve(ctx context.Context, invoice ports.Invoice) (bool, error) {
	result, err := r.DB.ExecContext(ctx, `
  INSERT INTO payment_invoices (booking_id, amount, currency)
  VALUES ($1, $2, $3)
  ON CONFLICT (booking_id) DO NOTHING`, uuid.UUID(invoice.BookingID), invoice.Amount, invoice.Currency)
	if err != nil {
		return false, fmt.Errorf("reserve invoice attempt: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read reserved invoice count: %w", err)
	}
	return affected == 1, nil
}

func (r *InvoiceRepository) Save(ctx context.Context, invoice ports.Invoice) error {
	if invoice.PaymentID == uuid.Nil || invoice.PageURL == "" {
		return fmt.Errorf("cannot save incomplete provider invoice: %w", ports.ErrPaymentMismatch)
	}
	result, err := r.DB.ExecContext(ctx, `
  UPDATE payment_invoices SET payment_id = $2, page_url = $3
  WHERE booking_id = $1 AND amount = $4 AND currency = $5
    AND (payment_id IS NULL OR payment_id = $2)`, uuid.UUID(invoice.BookingID), invoice.PaymentID, invoice.PageURL, invoice.Amount, invoice.Currency)
	if err != nil {
		return fmt.Errorf("save provider invoice: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read saved invoice count: %w", err)
	}
	if affected != 1 {
		return fmt.Errorf("reserved attempt differs from provider invoice: %w", ports.ErrPaymentMismatch)
	}
	return nil
}

var _ ports.InvoiceRepository = (*InvoiceRepository)(nil)

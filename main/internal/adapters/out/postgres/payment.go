package postgres

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// InvoiceRepository persists invoices through the shared, instrumented pgx pool.
type InvoiceRepository struct{ DB DB }

const invoiceColumns = `booking_id, payment_id, amount, currency, page_url`

func scanInvoice(row pgx.Row) (ports.Invoice, error) {
	var invoice ports.Invoice
	var bookingID, paymentID pgtype.UUID
	var pageURL pgtype.Text
	if err := row.Scan(&bookingID, &paymentID, &invoice.Amount, &invoice.Currency, &pageURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return invoice, model.ErrNotFound
		}
		return invoice, err
	}
	invoice.BookingID = model.BookingID(FromPGUUID(bookingID))
	if paymentID.Valid {
		invoice.PaymentID = FromPGUUID(paymentID)
	}
	invoice.PageURL = pageURL.String
	return invoice, nil
}

func (r *InvoiceRepository) GetByBooking(ctx context.Context, bookingID model.BookingID) (ports.Invoice, error) {
	invoice, err := scanInvoice(r.DB.QueryRow(ctx, `SELECT `+invoiceColumns+` FROM payment_invoices WHERE booking_id = $1`, ToPGUUID(uuid.UUID(bookingID))))
	if err != nil {
		return invoice, fmt.Errorf("get invoice by booking: %w", err)
	}
	return invoice, nil
}

func (r *InvoiceRepository) GetByPayment(ctx context.Context, paymentID uuid.UUID) (ports.Invoice, error) {
	invoice, err := scanInvoice(r.DB.QueryRow(ctx, `SELECT `+invoiceColumns+` FROM payment_invoices WHERE payment_id = $1`, ToPGUUID(paymentID)))
	if err != nil {
		return invoice, fmt.Errorf("get invoice by payment: %w", err)
	}
	return invoice, nil
}

func (r *InvoiceRepository) Reserve(ctx context.Context, invoice ports.Invoice) (bool, error) {
	result, err := r.DB.Exec(ctx, `
  INSERT INTO payment_invoices (booking_id, amount, currency)
  SELECT id, $2::bigint, $3::text FROM orders
  WHERE id = $1 AND status = 'pending' AND total = $2 AND hold_expires_at > now()
  FOR UPDATE
  ON CONFLICT (booking_id) DO NOTHING`, ToPGUUID(uuid.UUID(invoice.BookingID)), invoice.Amount, invoice.Currency)
	if err != nil {
		return false, fmt.Errorf("reserve invoice attempt: %w", err)
	}
	return result.RowsAffected() == 1, nil
}

func (r *InvoiceRepository) Release(ctx context.Context, invoice ports.Invoice) error {
	_, err := r.DB.Exec(ctx, `
  DELETE FROM payment_invoices
  WHERE booking_id = $1 AND amount = $2 AND currency = $3 AND payment_id IS NULL`,
		ToPGUUID(uuid.UUID(invoice.BookingID)), invoice.Amount, invoice.Currency)
	if err != nil {
		return fmt.Errorf("release invoice attempt: %w", err)
	}
	return nil
}

func (r *InvoiceRepository) Save(ctx context.Context, invoice ports.Invoice) error {
	if invoice.PaymentID == uuid.Nil() || invoice.PageURL == "" {
		return fmt.Errorf("cannot save incomplete provider invoice: %w", ports.ErrPaymentMismatch)
	}
	result, err := r.DB.Exec(ctx, `
  UPDATE payment_invoices SET payment_id = $2, page_url = $3
  WHERE booking_id = $1 AND amount = $4 AND currency = $5
    AND (payment_id IS NULL OR payment_id = $2)`, ToPGUUID(uuid.UUID(invoice.BookingID)), ToPGUUID(invoice.PaymentID), invoice.PageURL, invoice.Amount, invoice.Currency)
	if err != nil {
		return fmt.Errorf("save provider invoice: %w", err)
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("reserved attempt differs from provider invoice: %w", ports.ErrPaymentMismatch)
	}
	return nil
}

var _ ports.InvoiceRepository = (*InvoiceRepository)(nil)

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// InvoiceRepository only owns payment metadata, not bookings, seats or tickets.
type InvoiceRepository struct{ DB *sql.DB }

func scan(row *sql.Row) (ports.Invoice, error) {
	var i ports.Invoice
	var booking uuid.UUID
	var payment sql.NullString
	var page sql.NullString
	e := row.Scan(&booking, &payment, &i.Amount, &i.Currency, &page)
	if errors.Is(e, sql.ErrNoRows) {
		return i, model.ErrNotFound
	}
	if e != nil {
		return i, e
	}
	i.BookingID = model.BookingID(booking)
	if payment.Valid {
		i.PaymentID, e = uuid.Parse(payment.String)
	}
	i.PageURL = page.String
	return i, e
}

const columns = `booking_id,payment_id::text,amount,currency,page_url`

func (r *InvoiceRepository) GetByBooking(ctx context.Context, id model.BookingID) (ports.Invoice, error) {
	return scan(r.DB.QueryRowContext(ctx, `SELECT `+columns+` FROM payment_invoices WHERE booking_id=$1`, uuid.UUID(id)))
}
func (r *InvoiceRepository) GetByPayment(ctx context.Context, id uuid.UUID) (ports.Invoice, error) {
	return scan(r.DB.QueryRowContext(ctx, `SELECT `+columns+` FROM payment_invoices WHERE payment_id=$1`, id))
}
func (r *InvoiceRepository) Reserve(ctx context.Context, i ports.Invoice) (bool, error) {
	res, e := r.DB.ExecContext(ctx, `INSERT INTO payment_invoices(booking_id,amount,currency) VALUES($1,$2,$3) ON CONFLICT(booking_id) DO NOTHING`, uuid.UUID(i.BookingID), i.Amount, i.Currency)
	if e != nil {
		return false, e
	}
	n, e := res.RowsAffected()
	return n == 1, e
}
func (r *InvoiceRepository) Save(ctx context.Context, i ports.Invoice) error {
	if i.PaymentID == uuid.Nil || i.PageURL == "" {
		return ports.ErrPaymentMismatch
	}
	res, e := r.DB.ExecContext(ctx, `UPDATE payment_invoices SET payment_id=$2,page_url=$3 WHERE booking_id=$1 AND amount=$4 AND currency=$5 AND (payment_id IS NULL OR payment_id=$2)`, uuid.UUID(i.BookingID), i.PaymentID, i.PageURL, i.Amount, i.Currency)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n != 1 {
		return ports.ErrPaymentMismatch
	}
	return e
}

var _ ports.InvoiceRepository = (*InvoiceRepository)(nil)

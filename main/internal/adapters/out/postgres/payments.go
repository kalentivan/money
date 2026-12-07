package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func (s *Store) GetPayment(ctx context.Context, id model.BookingID) (*ports.Payment, error) {
	var p ports.Payment
	var ext sql.NullString
	var page sql.NullString
	e := s.DB.QueryRowContext(ctx, `SELECT id,booking_id,gateway_payment_id::text,amount,currency,status,checkout_url FROM booking_payments WHERE booking_id=$1 ORDER BY created_at DESC LIMIT 1`, uuid.UUID(id)).Scan(&p.ID, &p.BookingID, &ext, &p.Amount, &p.Currency, &p.Status, &page)
	if e != nil {
		return nil, translate(e)
	}
	if ext.Valid {
		p.ExternalID, e = uuid.Parse(ext.String)
		if e != nil {
			return nil, e
		}
	}
	p.PageURL = page.String
	return &p, nil
}
func (s *Store) PreparePayment(ctx context.Context, id model.BookingID) (*ports.Payment, error) {
	return s.GetPayment(ctx, id)
}
func (s *Store) SaveInvoice(ctx context.Context, p ports.Payment, i ports.GatewayInvoice) error {
	if i.Reference != p.BookingID.String() || i.Amount != p.Amount || i.Currency != p.Currency || i.ID == uuid.Nil {
		return ports.ErrPaymentMismatch
	}
	res, e := s.DB.ExecContext(ctx, `UPDATE booking_payments SET gateway_payment_id=$2,checkout_url=$3,status=CASE WHEN status='creating' THEN 'pending' ELSE status END,updated_at=now() WHERE id=$1 AND (gateway_payment_id IS NULL OR gateway_payment_id=$2)`, p.ID, i.ID, i.PageURL)
	if e != nil {
		return translate(e)
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ports.ErrConflict
	}
	return nil
}
func (s *Store) AcceptNotice(ctx context.Context, n ports.PaymentNotice) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		// Booking first, then payment: same lock order as confirmation and cancellation.
		var total model.Money
		if e := t.QueryRowContext(ctx, `SELECT total FROM orders WHERE id=$1 FOR UPDATE`, n.BookingID).Scan(&total); e != nil {
			return e
		}
		var p ports.Payment
		e := t.QueryRowContext(ctx, `SELECT id,amount,currency,status FROM booking_payments WHERE booking_id=$1 AND gateway_payment_id=$2 FOR UPDATE`, n.BookingID, n.PaymentID).Scan(&p.ID, &p.Amount, &p.Currency, &p.Status)
		if errors.Is(e, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		if e != nil {
			return e
		}
		if p.Amount != n.Amount || total != n.Amount || p.Currency != n.Currency {
			return ports.ErrPaymentMismatch
		}
		typ := ports.OutboxType("payment.acquired")
		target := "paid"
		switch n.Status {
		case "paid":
			if p.Status == "paid" || p.Status == "late_paid" || p.Status == "refunded" {
				return nil
			}
		case "refunded":
			typ = "payment.refunded"
			target = "refunded"
			if p.Status == "refunded" {
				return nil
			}
			if p.Status != "paid" && p.Status != "late_paid" && p.Status != "refunding" {
				return ports.ErrConflict
			}
		default:
			return ports.ErrPaymentMismatch
		}
		if _, e = t.ExecContext(ctx, `UPDATE booking_payments SET status=$2,gateway_refund_id=CASE WHEN $2='refunded' THEN $3 ELSE gateway_refund_id END,updated_at=now() WHERE id=$1`, p.ID, target, n.RefundID); e != nil {
			return e
		}
		raw, e := json.Marshal(n)
		if e != nil {
			return e
		}
		o := ports.NewOutbox(typ, raw)
		// The same provider transition always has the same message ID.
		o.ID = ports.OutboxID(uuid.NewSHA1(uuid.NameSpaceOID, []byte(n.PaymentID.String()+":"+n.Status)))
		return outbox(ctx, t, o)
	})
}

func (s *Store) RecoveryPayments(ctx context.Context) ([]ports.Payment, error) {
	rows, e := s.DB.QueryContext(ctx, `WITH selected AS (
 SELECT p.id FROM booking_payments p JOIN orders o ON o.id=p.booking_id
 WHERE p.gateway_payment_id IS NOT NULL AND (p.status IN ('pending','refunding') OR (p.status IN ('paid','late_paid') AND o.status NOT IN ('paid','refunded')))
 ORDER BY p.updated_at,p.id LIMIT 100 FOR UPDATE OF p SKIP LOCKED
) UPDATE booking_payments p SET updated_at=now() FROM selected s WHERE p.id=s.id
RETURNING p.id,p.booking_id,p.gateway_payment_id,p.amount,p.currency,p.status`)
	if e != nil {
		return nil, e
	}
	defer func() { _ = rows.Close() }()
	out := []ports.Payment{}
	for rows.Next() {
		var p ports.Payment
		if e = rows.Scan(&p.ID, &p.BookingID, &p.ExternalID, &p.Amount, &p.Currency, &p.Status); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RecordFailure(ctx context.Context, id uuid.UUID) error {
	_, e := s.DB.ExecContext(ctx, `UPDATE booking_payments SET status='failed',updated_at=now() WHERE id=$1 AND status IN ('creating','pending')`, id)
	return e
}

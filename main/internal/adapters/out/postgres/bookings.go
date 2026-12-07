package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"sort"
	"time"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadBooking(ctx context.Context, q queryer, id model.BookingID, lock bool) (*model.Booking, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	b := &model.Booking{ID: id}
	var uid, eid uuid.UUID
	e := q.QueryRowContext(ctx, `SELECT buyer_id,event_id,status,total,hold_expires_at,created_at,promo_code,discount_percent FROM orders WHERE id=$1`+suffix, uuid.UUID(id)).Scan(&uid, &eid, &b.Status, &b.TotalPrice, &b.ExpiresAt, &b.CreatedAt, &b.PromoCode, &b.DiscountPercent)
	if e != nil {
		return nil, translate(e)
	}
	b.UserID = model.UserID(uid)
	b.EventID = model.EventID(eid)
	rows, e := q.QueryContext(ctx, `SELECT s.id,s.event_id,s.row_label,s.seat_number::text,s.price,s.status,s.expires_at FROM order_items i JOIN event_seats s ON s.id=i.seat_id WHERE i.order_id=$1 ORDER BY s.id`, uuid.UUID(id))
	if e != nil {
		return nil, e
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		s, e := scanSeat(rows)
		if e != nil {
			return nil, e
		}
		b.Seats = append(b.Seats, *s)
	}
	return b, rows.Err()
}
func (r *Bookings) GetByID(ctx context.Context, id model.BookingID) (*model.Booking, error) {
	return loadBooking(ctx, r.DB, id, false)
}
func (r *Bookings) list(ctx context.Context, where string, args ...any) ([]*model.Booking, error) {
	rows, e := r.DB.QueryContext(ctx, `SELECT id FROM orders WHERE `+where+` ORDER BY created_at DESC`, args...)
	if e != nil {
		return nil, e
	}
	var ids []model.BookingID
	for rows.Next() {
		var id uuid.UUID
		if e = rows.Scan(&id); e != nil {
			_ = rows.Close()
			return nil, e
		}
		ids = append(ids, model.BookingID(id))
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil {
		return nil, e
	}
	result := make([]*model.Booking, 0, len(ids))
	for _, id := range ids {
		b, e := r.GetByID(ctx, id)
		if e != nil {
			return nil, e
		}
		result = append(result, b)
	}
	return result, nil
}
func (r *Bookings) GetByUser(ctx context.Context, id model.UserID) ([]*model.Booking, error) {
	return r.list(ctx, "buyer_id=$1", uuid.UUID(id))
}
func (r *Bookings) GetByEventAndStatus(ctx context.Context, id model.EventID, status model.BookingStatus) ([]*model.Booking, error) {
	return r.list(ctx, "event_id=$1 AND status=$2", uuid.UUID(id), status)
}
func (r *Bookings) GetExpiredPendingBookings(ctx context.Context, now time.Time, limit int) ([]*model.Booking, error) {
	return r.list(ctx, "status='pending' AND hold_expires_at<=$1 AND id IN (SELECT id FROM orders WHERE status='pending' AND hold_expires_at<=$1 ORDER BY hold_expires_at LIMIT $2)", now, limit)
}
func (r *Bookings) CountActiveByUser(ctx context.Context, id model.UserID) (int, error) {
	var n int
	e := r.DB.QueryRowContext(ctx, `SELECT count(*) FROM orders WHERE buyer_id=$1 AND status='pending' AND hold_expires_at>now()`, uuid.UUID(id)).Scan(&n)
	return n, e
}
func (r *Bookings) CreateWithOutbox(ctx context.Context, b *model.Booking, o *ports.Outbox) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		// User lock serializes the active-hold limit across replicas.
		var u uuid.UUID
		if e := t.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, uuid.UUID(b.UserID)).Scan(&u); e != nil {
			return e
		}
		var n int
		if e := t.QueryRowContext(ctx, `SELECT count(*) FROM orders WHERE buyer_id=$1 AND status='pending' AND hold_expires_at>now()`, u).Scan(&n); e != nil {
			return e
		}
		if n >= 3 {
			return ports.ErrConflict
		}
		var eventStatus string
		var starts time.Time
		if e := t.QueryRowContext(ctx, `SELECT status,starts_at FROM events WHERE id=$1 FOR SHARE`, uuid.UUID(b.EventID)).Scan(&eventStatus, &starts); e != nil {
			return e
		}
		if eventStatus != "planned" || !time.Now().Before(starts) {
			return model.ErrEventAlreadyStarted
		}
		_, e := t.ExecContext(ctx, `INSERT INTO orders(id,buyer_id,event_id,status,total,hold_expires_at,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, uuid.UUID(b.ID), u, uuid.UUID(b.EventID), b.Status, b.TotalPrice, b.ExpiresAt, b.CreatedAt)
		if e != nil {
			return e
		}
		seats := append([]model.Seat(nil), b.Seats...)
		sort.Slice(seats, func(i, j int) bool { return uuid.UUID(seats[i].ID).String() < uuid.UUID(seats[j].ID).String() })
		var total model.Money
		for _, s := range seats {
			var price model.Money
			e = t.QueryRowContext(ctx, `UPDATE event_seats SET status='booked',expires_at=$3,reserved_order_id=$4 WHERE id=$1 AND event_id=$2 AND (status='free' OR (status='booked' AND expires_at<=now())) RETURNING price`, uuid.UUID(s.ID), uuid.UUID(b.EventID), b.ExpiresAt, uuid.UUID(b.ID)).Scan(&price)
			if errors.Is(e, sql.ErrNoRows) {
				return ports.ErrConflict
			}
			if e != nil {
				return e
			}
			total += price
			if _, e = t.ExecContext(ctx, `INSERT INTO order_items(order_id,seat_id) VALUES($1,$2)`, uuid.UUID(b.ID), uuid.UUID(s.ID)); e != nil {
				return e
			}
		}
		if total != b.TotalPrice || total <= 0 || total > 9007199254740991 {
			return ports.ErrConflict
		}
		return outbox(ctx, t, o)
	})
}
func (r *Bookings) UpdateWithOutbox(ctx context.Context, b *model.Booking, o *ports.Outbox) error {
	if o.EventType == ports.OutboxBookingCancelled {
		return r.CancelWithOutbox(ctx, b, o)
	}
	return r.tx(ctx, func(t *sql.Tx) error {
		current, e := loadBooking(ctx, t, b.ID, true)
		if e != nil {
			return e
		}
		if current.Status != b.Status {
			return ports.ErrConflict
		}
		switch o.EventType {
		case ports.OutboxBookingPayRequest:
			if current.Status != model.BookingStatusPending || !time.Now().Before(current.ExpiresAt) {
				return model.ErrBookingExpired
			}
			if current.TotalPrice != b.TotalPrice {
				return ports.ErrConflict
			}
			_, e = t.ExecContext(ctx, `INSERT INTO booking_payments(id,booking_id,amount,currency,status) VALUES($1,$1,$2,'RUB','creating') ON CONFLICT DO NOTHING`, uuid.UUID(b.ID), b.TotalPrice)
			if e != nil {
				return e
			}
			// One payment request per booking; repeated API calls return the existing invoice.
			var exists bool
			e = t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM outbox WHERE message_type='booking.pay.request' AND payload->>'booking_id'=$1)`, uuid.UUID(b.ID).String()).Scan(&exists)
			if e != nil {
				return e
			}
			if exists {
				return nil
			}
		case ports.OutboxBookingRefundRequest:
			var requested bool
			if e = t.QueryRowContext(ctx, `SELECT refund_requested FROM orders WHERE id=$1`, uuid.UUID(b.ID)).Scan(&requested); e != nil {
				return e
			}
			if requested {
				return nil
			}
			if _, e = t.ExecContext(ctx, `UPDATE orders SET refund_requested=true WHERE id=$1`, uuid.UUID(b.ID)); e != nil {
				return e
			}
			// Tickets remain valid until gateway confirmation; entry must reject refund_requested.
			var invalid int
			if e = t.QueryRowContext(ctx, `SELECT count(*) FROM tickets t JOIN order_items i ON i.id=t.order_item_id WHERE i.order_id=$1 AND t.status<>'valid'`, uuid.UUID(b.ID)).Scan(&invalid); e != nil {
				return e
			}
			if invalid != 0 {
				return model.ErrTicketCannotBeRefund
			}
		default:
			var exists bool
			if e = t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM booking_payments WHERE booking_id=$1)`, uuid.UUID(b.ID)).Scan(&exists); e != nil {
				return e
			}
			if exists || current.PromoCode != "" {
				return ports.ErrConflict
			}
			_, e = t.ExecContext(ctx, `UPDATE orders SET total=$2,promo_code=$3,discount_percent=$4 WHERE id=$1`, uuid.UUID(b.ID), b.TotalPrice, b.PromoCode, b.DiscountPercent)
			if e != nil {
				return e
			}
		}
		return outbox(ctx, t, o)
	})
}
func freeSeats(ctx context.Context, t *sql.Tx, id model.BookingID) error {
	_, e := t.ExecContext(ctx, `UPDATE event_seats SET status='free',expires_at=NULL,reserved_order_id=NULL WHERE reserved_order_id=$1`, uuid.UUID(id))
	return e
}
func (r *Bookings) CancelWithOutbox(ctx context.Context, b *model.Booking, o *ports.Outbox) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		c, e := loadBooking(ctx, t, b.ID, true)
		if e != nil {
			return e
		}
		if c.Status != model.BookingStatusPending {
			return ports.ErrConflict
		}
		if _, e = t.ExecContext(ctx, `UPDATE orders SET status='cancelled' WHERE id=$1`, uuid.UUID(b.ID)); e != nil {
			return e
		}
		if e = freeSeats(ctx, t, b.ID); e != nil {
			return e
		}
		return outbox(ctx, t, o)
	})
}
func (r *Bookings) Release(ctx context.Context, id model.BookingID) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		c, e := loadBooking(ctx, t, id, true)
		if e != nil {
			return e
		}
		if !c.IsExpired(time.Now()) {
			return nil
		}
		if _, e = t.ExecContext(ctx, `UPDATE orders SET status='failed' WHERE id=$1`, uuid.UUID(id)); e != nil {
			return e
		}
		if e = freeSeats(ctx, t, id); e != nil {
			return e
		}
		p, e := json.Marshal(map[string]any{"booking_id": uuid.UUID(id).String(), "reason": "hold_expired"})
		if e != nil {
			return e
		}
		return outbox(ctx, t, ports.NewOutbox("booking.expired", p))
	})
}
func (r *Bookings) GetTicketsByBookingID(ctx context.Context, id model.BookingID) ([]*model.Ticket, error) {
	rows, e := r.DB.QueryContext(ctx, `SELECT t.id,t.seat_id,t.status,t.code FROM tickets t JOIN order_items i ON i.id=t.order_item_id WHERE i.order_id=$1 ORDER BY t.id`, uuid.UUID(id))
	if e != nil {
		return nil, e
	}
	defer func() { _ = rows.Close() }()
	out := make([]*model.Ticket, 0)
	for rows.Next() {
		var t model.Ticket
		var tid, sid uuid.UUID
		if e = rows.Scan(&tid, &sid, &t.Status, &t.Code); e != nil {
			return nil, e
		}
		t.ID = model.TicketID(tid)
		t.SeatID = model.SeatID(sid)
		out = append(out, &t)
	}
	return out, rows.Err()
}
func (r *Bookings) SavePaymentResultWithOutbox(ctx context.Context, msg ports.InboxMessage, b *model.Booking, tickets []*model.Ticket, o *ports.Outbox) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		c, e := loadBooking(ctx, t, b.ID, true)
		if e != nil {
			return e
		}
		if c.Status == model.BookingStatusPaid {
			return model.ErrBookingAlreadyPaid
		}
		if c.Status == model.BookingStatusRefunded {
			return ports.ErrAlreadyProcessed
		}
		if e = inbox(ctx, t, msg); e != nil {
			return e
		}
		var ps string
		if e = t.QueryRowContext(ctx, `SELECT status FROM booking_payments WHERE booking_id=$1 AND status IN ('paid','late_paid') ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, uuid.UUID(b.ID)).Scan(&ps); e != nil {
			return e
		}
		if b.Status == model.BookingStatusPaid {
			if c.Status != model.BookingStatusPending || !time.Now().Before(c.ExpiresAt) {
				return ports.ErrConflict
			}
			var es string
			var start time.Time
			if e = t.QueryRowContext(ctx, `SELECT status,starts_at FROM events WHERE id=$1 FOR SHARE`, uuid.UUID(b.EventID)).Scan(&es, &start); e != nil {
				return e
			}
			if es != "planned" || !time.Now().Before(start) {
				return ports.ErrConflict
			}
			result, e := t.ExecContext(ctx, `UPDATE event_seats SET status='occupy',expires_at=NULL WHERE reserved_order_id=$1 AND status='booked' AND expires_at>now()`, uuid.UUID(b.ID))
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if int(n) != len(b.Seats) || len(tickets) != len(b.Seats) {
				return ports.ErrConflict
			}
			for _, ticket := range tickets {
				res, e := t.ExecContext(ctx, `INSERT INTO tickets(id,order_item_id,seat_id,code,status) SELECT $1,id,$3,$4,'valid' FROM order_items WHERE order_id=$2 AND seat_id=$3`, uuid.UUID(ticket.ID), uuid.UUID(b.ID), uuid.UUID(ticket.SeatID), uuid.UUID(ticket.ID).String())
				if e != nil {
					return e
				}
				n, e := res.RowsAffected()
				if e != nil {
					return e
				}
				if n != 1 {
					return fmt.Errorf("%w: ticket seat missing", ports.ErrConflict)
				}
			}
		} else {
			if e = freeSeats(ctx, t, b.ID); e != nil {
				return e
			}
		}
		if _, e = t.ExecContext(ctx, `UPDATE orders SET status=$2,refund_requested=$3 WHERE id=$1`, uuid.UUID(b.ID), b.Status, b.Status == model.BookingStatusFailed); e != nil {
			return e
		}
		return outbox(ctx, t, o)
	})
}
func (r *Bookings) ConfirmRefundWithOutbox(ctx context.Context, msg ports.InboxMessage, b *model.Booking, tickets []*model.Ticket, o *ports.Outbox) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		c, e := loadBooking(ctx, t, b.ID, true)
		if e != nil {
			return e
		}
		if c.Status == model.BookingStatusRefunded {
			return model.ErrBookingRefundAlreadyConfirmed
		}
		if c.Status != model.BookingStatusPaid && c.Status != model.BookingStatusFailed {
			return ports.ErrConflict
		}
		if e = inbox(ctx, t, msg); e != nil {
			return e
		}
		var paid bool
		if e = t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM booking_payments WHERE booking_id=$1 AND status='refunded')`, uuid.UUID(b.ID)).Scan(&paid); e != nil {
			return e
		}
		if !paid {
			return ports.ErrConflict
		}
		rows, e := t.QueryContext(ctx, `SELECT t.status FROM tickets t JOIN order_items i ON i.id=t.order_item_id WHERE i.order_id=$1 FOR UPDATE OF t`, uuid.UUID(b.ID))
		if e != nil {
			return e
		}
		n := 0
		for rows.Next() {
			var status string
			if e = rows.Scan(&status); e != nil {
				_ = rows.Close()
				return e
			}
			n++
			if status != "valid" {
				_ = rows.Close()
				return model.ErrTicketCannotBeRefund
			}
		}
		e = rows.Err()
		_ = rows.Close()
		if e != nil {
			return e
		}
		if n != len(tickets) {
			return ports.ErrConflict
		}
		if _, e = t.ExecContext(ctx, `UPDATE tickets SET status='refunded' WHERE order_item_id IN (SELECT id FROM order_items WHERE order_id=$1)`, uuid.UUID(b.ID)); e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, `UPDATE orders SET status='refunded',refund_requested=false WHERE id=$1`, uuid.UUID(b.ID)); e != nil {
			return e
		}
		if e = freeSeats(ctx, t, b.ID); e != nil {
			return e
		}
		return outbox(ctx, t, o)
	})
}

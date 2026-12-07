package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"strconv"
	"time"
)

func scanSeat(rows *sql.Rows) (*model.Seat, error) {
	var s model.Seat
	var id, eid uuid.UUID
	var until sql.NullTime
	e := rows.Scan(&id, &eid, &s.Row, &s.Number, &s.Price, &s.Status, &until)
	s.ID = model.SeatID(id)
	s.EventID = model.EventID(eid)
	if until.Valid {
		s.BookedUntil = &until.Time
	}
	return &s, e
}
func (r *Events) GetByID(ctx context.Context, id model.EventID) (*model.Event, error) {
	e := &model.Event{ID: id}
	var owner uuid.UUID
	var end time.Time
	err := r.DB.QueryRowContext(ctx, `SELECT owner_id,title,COALESCE(description,''),starts_at,ends_at,status FROM events WHERE id=$1`, uuid.UUID(id)).Scan(&owner, &e.Title, &e.Description, &e.StartTime, &end, &e.Status)
	if err != nil {
		return nil, translate(err)
	}
	e.OwnerID = model.UserID(owner)
	e.Duration = end.Sub(e.StartTime)
	rows, err := r.DB.QueryContext(ctx, `SELECT id,event_id,row_label,seat_number::text,price,CASE WHEN status='booked' AND expires_at<=now() THEN 'free' ELSE status END,expires_at FROM event_seats WHERE event_id=$1 ORDER BY row_label,seat_number`, uuid.UUID(id))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		s, err := scanSeat(rows)
		if err != nil {
			return nil, err
		}
		e.Seats = append(e.Seats, s)
	}
	e.Capacity = len(e.Seats)
	return e, rows.Err()
}
func (r *Events) list(ctx context.Context, where string, args ...any) ([]*model.Event, error) {
	rows, err := r.DB.QueryContext(ctx, `SELECT id FROM events WHERE `+where+` ORDER BY starts_at,id LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]*model.Event, 0, len(ids))
	for _, id := range ids {
		e, err := r.GetByID(ctx, model.EventID(id))
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}
func (r *Events) GetActiveAfter(ctx context.Context, now time.Time) ([]*model.Event, error) {
	return r.list(ctx, "status='planned' AND starts_at>$1", now)
}
func (r *Events) GetByOwner(ctx context.Context, id model.UserID) ([]*model.Event, error) {
	return r.list(ctx, "owner_id=$1", uuid.UUID(id))
}
func (r *Events) CreateWithOverlapCheck(ctx context.Context, e *model.Event) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		// The existing GiST exclusion constraint serializes intersecting ranges.
		_, err := t.ExecContext(ctx, `INSERT INTO events(id,owner_id,title,description,starts_at,ends_at,status) VALUES($1,$2,$3,$4,$5,$6,$7)`, uuid.UUID(e.ID), uuid.UUID(e.OwnerID), e.Title, e.Description, e.StartTime, e.EndTime(), e.Status)
		if err != nil {
			return err
		}
		for _, s := range e.Seats {
			num, err := strconv.Atoi(s.Number)
			if err != nil {
				return err
			}
			if _, err = t.ExecContext(ctx, `INSERT INTO event_seats(id,event_id,row_label,seat_number,price,status) VALUES($1,$2,$3,$4,$5,$6)`, uuid.UUID(s.ID), uuid.UUID(e.ID), s.Row, num, s.Price, s.Status); err != nil {
				return err
			}
		}
		return nil
	})
}
func (r *Events) Save(ctx context.Context, e *model.Event) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		var status string
		if err := t.QueryRowContext(ctx, `SELECT status FROM events WHERE id=$1 FOR UPDATE`, uuid.UUID(e.ID)).Scan(&status); err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `UPDATE events SET title=$2,description=$3,status=$4 WHERE id=$1`, uuid.UUID(e.ID), e.Title, e.Description, e.Status); err != nil {
			return err
		}
		if status != string(e.Status) {
			p, err := json.Marshal(map[string]string{"event_id": uuid.UUID(e.ID).String()})
			if err != nil {
				return err
			}
			return outbox(ctx, t, ports.NewOutbox(ports.OutboxEventCancelled, p))
		}
		return nil
	})
}
func (r *Events) MarkAsOccupy(ctx context.Context, ids []model.SeatID) error {
	return r.tx(ctx, func(t *sql.Tx) error {
		for _, id := range ids {
			res, err := t.ExecContext(ctx, `UPDATE event_seats SET status='occupy',expires_at=NULL WHERE id=$1 AND status='booked' AND reserved_order_id IS NOT NULL AND expires_at>now()`, uuid.UUID(id))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ports.ErrConflict
			}
		}
		return nil
	})
}
func (r *Bookings) PaymentCanBeApplied(ctx context.Context, id model.BookingID, now time.Time) (bool, error) {
	var ok bool
	err := r.DB.QueryRowContext(ctx, `SELECT o.status='pending' AND o.hold_expires_at>$2 AND e.status='planned' AND e.starts_at>$2 AND NOT EXISTS(SELECT 1 FROM order_items i JOIN event_seats s ON s.id=i.seat_id WHERE i.order_id=o.id AND (s.status<>'booked' OR s.reserved_order_id IS DISTINCT FROM o.id OR s.expires_at<=$2)) FROM orders o JOIN events e ON e.id=o.event_id WHERE o.id=$1`, uuid.UUID(id), now).Scan(&ok)
	return ok, translate(err)
}

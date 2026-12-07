package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"time"
)

type Store struct{ DB *sql.DB }
type Bookings struct{ *Store }
type Events struct{ *Store }
type Users struct{ *Store }

func New(db *sql.DB) *Store                      { return &Store{DB: db} }
func (s *Store) Check(ctx context.Context) error { return s.DB.PingContext(ctx) }
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	t, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer func() { _ = t.Rollback() }()
	if e = fn(t); e != nil {
		return translate(e)
	}
	return translate(t.Commit())
}
func translate(e error) error {
	if errors.Is(e, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	var p *pgconn.PgError
	if errors.As(e, &p) {
		switch p.Code {
		case "23505", "40001", "40P01":
			return fmt.Errorf("%w: %s", ports.ErrConflict, p.Code)
		case "23P01":
			return model.ErrEventOverlaps
		}
	}
	return e
}
func outbox(ctx context.Context, t *sql.Tx, o *ports.Outbox) error {
	if o == nil {
		return errors.New("missing outbox event")
	}
	_, e := t.ExecContext(ctx, `INSERT INTO outbox(message_id,message_type,payload,created_at) VALUES($1,$2,$3::jsonb,$4)`, uuid.UUID(o.ID), string(o.EventType), string(o.Payload), o.CreatedAt)
	return e
}
func inbox(ctx context.Context, t *sql.Tx, m ports.InboxMessage) error {
	if !m.IsValid() {
		return ports.ErrInvalidInboxMessage
	}
	r, e := t.ExecContext(ctx, `INSERT INTO inbox(consumer,message_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, m.Consumer, m.MessageID)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n == 0 {
		return ports.ErrAlreadyProcessed
	}
	return nil
}
func (s *Store) IsProcessed(ctx context.Context, m ports.InboxMessage) (bool, error) {
	var yes bool
	e := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox WHERE consumer=$1 AND message_id=$2)`, m.Consumer, m.MessageID).Scan(&yes)
	return yes, e
}
func (u *Users) GetByID(ctx context.Context, id model.UserID) (*model.User, error) {
	var name, role string
	e := u.DB.QueryRowContext(ctx, `SELECT name,role FROM users WHERE id=$1`, uuid.UUID(id)).Scan(&name, &role)
	if e != nil {
		return nil, translate(e)
	}
	switch role {
	case "buyer":
		role = "client"
	case "organizer":
		role = "owner"
	}
	return &model.User{ID: id, Name: name, Role: model.Role(role)}, nil
}
func (s *Store) Deliver(ctx context.Context, publish func(context.Context, *ports.Outbox) error) (bool, error) {
	found := false
	e := s.tx(ctx, func(t *sql.Tx) error {
		var o ports.Outbox
		var id uuid.UUID
		e := t.QueryRowContext(ctx, `SELECT message_id,message_type,payload,created_at FROM outbox WHERE published_at IS NULL AND available_at<=now() ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &o.EventType, &o.Payload, &o.CreatedAt)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		found = true
		o.ID = ports.OutboxID(id)
		if e = publish(ctx, &o); e != nil {
			_, dbErr := t.ExecContext(ctx, `UPDATE outbox SET attempts=attempts+1,available_at=now()+interval '5 seconds' WHERE message_id=$1`, id)
			if dbErr != nil {
				return dbErr
			}
			return nil
		}
		_, e = t.ExecContext(ctx, `UPDATE outbox SET published_at=now(),attempts=attempts+1 WHERE message_id=$1`, id)
		return e
	})
	return found, e
}
func (s *Store) CompleteRequest(ctx context.Context, m ports.InboxMessage, o *ports.Outbox) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if e := inbox(ctx, t, m); e != nil {
			return e
		}
		if o != nil {
			return outbox(ctx, t, o)
		}
		return nil
	})
}
func (s *Store) Expire(ctx context.Context, now time.Time, limit int) error {
	rows, e := s.DB.QueryContext(ctx, `SELECT id FROM orders WHERE status='pending' AND hold_expires_at<=$1 ORDER BY hold_expires_at LIMIT $2`, now, limit)
	if e != nil {
		return e
	}
	var ids []model.BookingID
	for rows.Next() {
		var id uuid.UUID
		if e = rows.Scan(&id); e != nil {
			_ = rows.Close()
			return e
		}
		ids = append(ids, model.BookingID(id))
	}
	e = rows.Err()
	_ = rows.Close()
	if e != nil {
		return e
	}
	b := &Bookings{s}
	for _, id := range ids {
		if e = b.Release(ctx, id); e != nil {
			return e
		}
	}
	return nil
}

var _ ports.BookingRepository = (*Bookings)(nil)
var _ ports.EventRepository = (*Events)(nil)
var _ ports.UserRepository = (*Users)(nil)
var _ ports.PaymentRepository = (*Store)(nil)
var _ ports.OutboxRepository = (*Store)(nil)

func (s *Store) Notify(ctx context.Context, id uuid.UUID, typ string, raw []byte) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if e := inbox(ctx, t, ports.NewInboxMessage("notifications.audit", id)); e != nil {
			if errors.Is(e, ports.ErrAlreadyProcessed) {
				return nil
			}
			return e
		}
		_, e := t.ExecContext(ctx, `INSERT INTO notifications(message_id,message_type,payload) VALUES($1,$2,$3::jsonb) ON CONFLICT DO NOTHING`, id, typ, string(raw))
		return e
	})
}

package postgres

import (
	"context"
	"github.com/google/uuid"
	"time"
)

func (s *Store) CreateSession(ctx context.Context, hash string, id uuid.UUID, until time.Time) error {
	_, e := s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,$3)`, hash, id, until)
	return e
}
func (s *Store) SessionUser(ctx context.Context, hash string) (uuid.UUID, error) {
	var id uuid.UUID
	e := s.DB.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE token_hash=$1 AND expires_at>now()`, hash).Scan(&id)
	return id, translate(e)
}
func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, e := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, hash)
	return e
}

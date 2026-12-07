package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"time"
)

type Auth struct {
	Users    ports.UserRepository
	Sessions ports.Sessions
}

func tokenHash(token string) string {
	s := sha256.Sum256([]byte(token))
	return hex.EncodeToString(s[:])
}
func (a *Auth) Login(ctx context.Context, id uuid.UUID) (string, error) {
	u, e := a.Users.GetByID(ctx, model.UserID(id))
	if e != nil {
		return "", e
	}
	if u.Role != model.RoleClient {
		return "", model.ErrForbidden
	}
	raw := make([]byte, 32)
	if _, e = rand.Read(raw); e != nil {
		return "", e
	}
	token := hex.EncodeToString(raw)
	e = a.Sessions.CreateSession(ctx, tokenHash(token), id, time.Now().Add(12*time.Hour))
	return token, e
}
func (a *Auth) Current(ctx context.Context, token string) (uuid.UUID, error) {
	return a.Sessions.SessionUser(ctx, tokenHash(token))
}
func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.Sessions.DeleteSession(ctx, tokenHash(token))
}

package ports

import (
	"context"
	"github.com/google/uuid"
	"time"
)

type Sessions interface {
	CreateSession(context.Context, string, uuid.UUID, time.Time) error
	SessionUser(context.Context, string) (uuid.UUID, error)
	DeleteSession(context.Context, string) error
}

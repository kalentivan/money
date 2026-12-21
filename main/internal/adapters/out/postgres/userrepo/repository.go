// Package userrepo реализует ports.UserRepository поверх PostgreSQL.
package userrepo

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	pgbase "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

var _ ports.UserRepository = (*Repository)(nil)

// Repository — PostgreSQL-репозиторий пользователей.
type Repository struct {
	db     pgbase.DB
	tracer trace.Tracer
}

// New создаёт репозиторий пользователей. Необязательный provider позволяет
// направлять спаны в тот же TracerProvider, что и остальные репозитории.
func New(db pgbase.DB, provider ...trace.TracerProvider) *Repository {
	var tp trace.TracerProvider
	if len(provider) > 0 {
		tp = provider[0]
	}
	return &Repository{db: db, tracer: pgbase.NewTracer(tp)}
}

// GetByID возвращает пользователя или model.ErrNotFound.
func (r *Repository) GetByID(ctx context.Context, id model.UserID) (_ *model.User, err error) {
	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.UserRepository.GetByID",
		attribute.String("user.id", uuid.UUID(id).String()),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	const query = `SELECT id, name, role FROM users WHERE id = $1`

	var (
		pgID pgtype.UUID
		name string
		role string
	)
	if err := r.db.QueryRow(ctx, query, pgbase.ToPGUUID(uuid.UUID(id))).Scan(&pgID, &name, &role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("получение пользователя %s: %w", uuid.UUID(id), err)
	}

	return &model.User{
		ID:   model.UserID(pgbase.FromPGUUID(pgID)),
		Name: name,
		Role: model.Role(role),
	}, nil
}

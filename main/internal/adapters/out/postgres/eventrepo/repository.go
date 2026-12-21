package eventrepo

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	pgbase "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// EventRepository реализует ports.EventRepository поверх PostgreSQL.
var _ ports.EventRepository = (*Repository)(nil)

type Repository struct {
	db     pgbase.DB
	tracer trace.Tracer
}

// NewEventRepository создаёт PostgreSQL-репозиторий мероприятий.
// Необязательный provider позволяет направить спаны репозитория в тот же
// TracerProvider, что передан в NewPool; без него используется глобальный.
func New(db pgbase.DB, provider ...trace.TracerProvider) *Repository {
	var tp trace.TracerProvider
	if len(provider) > 0 {
		tp = provider[0]
	}
	return &Repository{db: db, tracer: pgbase.NewTracer(tp)}
}

// GetByID возвращает мероприятие вместе со схемой мест или domainModel.ErrNotFound.
func (r *Repository) GetByID(ctx context.Context, id domainModel.EventID) (_ *domainModel.Event, err error) {
	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.GetByID",
		attribute.String("event.id", uuid.UUID(id).String()),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	const eventQuery = `
		SELECT id, owner_id, title, COALESCE(description, ''), starts_at, ends_at, status
		FROM events
		WHERE id = $1
	`

	event, err := scanEventRow(r.db.QueryRow(ctx, eventQuery, pgbase.ToPGUUID(uuid.UUID(id))))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domainModel.ErrNotFound
		}
		return nil, fmt.Errorf("получение мероприятия %s: %w", uuid.UUID(id), err)
	}

	seats, err := r.loadSeatsForEvents(ctx, []domainModel.EventID{event.ID})
	if err != nil {
		return nil, err
	}
	event.Seats = seats[event.ID]
	event.Capacity = len(event.Seats)

	return event, nil
}

// GetActiveAfter возвращает страницу запланированных мероприятий, начинающихся после t (для афиши).
// Второе возвращаемое значение — общее количество мероприятий до применения limit/offset.
func (r *Repository) GetActiveAfter(
	ctx context.Context, t time.Time, limit, offset int,
) (_ []*domainModel.Event, total int, err error) {
	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.GetActiveAfter",
		attribute.String("after", t.UTC().Format(time.RFC3339Nano)),
		attribute.Int("limit", limit),
		attribute.Int("offset", offset),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	const query = `
		SELECT id, owner_id, title, COALESCE(description, ''), starts_at, ends_at, status,
		       COUNT(*) OVER() AS total
		FROM events
		WHERE status = 'planned' AND starts_at > $1
		ORDER BY starts_at ASC, id ASC
		LIMIT $2 OFFSET $3
	`

	events, total, err := r.queryAfishaEvents(ctx, query, t, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	if len(events) > 0 {
		return events, total, nil
	}

	// COUNT(*) OVER() не даёт ни одной строки, когда offset выходит за пределы выборки.
	// Получаем общее количество отдельным запросом, чтобы total оставался
	// корректным и для пустой страницы.
	const countQuery = `
		SELECT COUNT(*)
		FROM events
		WHERE status = 'planned' AND starts_at > $1
	`
	var rawTotal int64
	if err := r.db.QueryRow(ctx, countQuery, t).Scan(&rawTotal); err != nil {
		return nil, 0, fmt.Errorf("подсчёт мероприятий афиши: %w", err)
	}
	return events, int(rawTotal), nil
}

// GetByOwner возвращает все мероприятия указанного организатора.
func (r *Repository) GetByOwner(ctx context.Context, ownerID domainModel.UserID) (_ []*domainModel.Event, err error) {
	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.GetByOwner",
		attribute.String("owner.id", uuid.UUID(ownerID).String()),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	const query = `
		SELECT id, owner_id, title, COALESCE(description, ''), starts_at, ends_at, status
		FROM events
		WHERE owner_id = $1
		ORDER BY starts_at DESC, id ASC
	`

	return r.queryEventsWithSeats(ctx, query, pgbase.ToPGUUID(uuid.UUID(ownerID)))
}

// CreateWithOverlapCheck атомарно создаёт мероприятие и его места, проверяя отсутствие
// пересечения по времени среди planned-мероприятий того же организатора.
func (r *Repository) CreateWithOverlapCheck(ctx context.Context, event *domainModel.Event) (err error) {
	if event == nil {
		return fmt.Errorf("%w: мероприятие не передано", domainModel.ErrEventCannotBeCreated)
	}

	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.CreateWithOverlapCheck",
		attribute.String("event.id", uuid.UUID(event.ID).String()),
		attribute.String("owner.id", uuid.UUID(event.OwnerID).String()),
		attribute.Int("event.seats_count", len(event.Seats)),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции создания мероприятия: %w", err)
	}
	defer pgbase.TxRollback(ctx, tx)

	// Сериализуем создание мероприятий одного организатора блокировкой строки users.
	const lockOwnerQuery = `SELECT id FROM users WHERE id = $1 FOR UPDATE`
	var lockedOwner pgtype.UUID
	if err = tx.QueryRow(ctx, lockOwnerQuery, pgbase.ToPGUUID(uuid.UUID(event.OwnerID))).Scan(&lockedOwner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domainModel.ErrNotFound
		}
		return fmt.Errorf("блокировка организатора %s: %w", uuid.UUID(event.OwnerID), err)
	}

	// Интервал [starts_at, ends_at): соприкасающиеся мероприятия не пересекаются.
	const overlapQuery = `
		SELECT EXISTS(
			SELECT 1
			FROM events
			WHERE owner_id = $1
			  AND status = 'planned'
			  AND starts_at < $3
			  AND ends_at > $2
		)
	`
	var overlaps bool
	if err = tx.QueryRow(
		ctx,
		overlapQuery,
		pgbase.ToPGUUID(uuid.UUID(event.OwnerID)),
		event.StartTime,
		event.EndTime(),
	).Scan(&overlaps); err != nil {
		return fmt.Errorf("проверка пересечения мероприятий: %w", err)
	}
	if overlaps {
		return domainModel.ErrEventOverlaps
	}

	const insertEventQuery = `
		INSERT INTO events (id, owner_id, title, description, starts_at, ends_at, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`
	_, err = tx.Exec(
		ctx,
		insertEventQuery,
		pgbase.ToPGUUID(uuid.UUID(event.ID)),
		pgbase.ToPGUUID(uuid.UUID(event.OwnerID)),
		event.Title,
		event.Description,
		event.StartTime,
		event.EndTime(),
		string(event.Status),
	)
	if err != nil {
		if pgbase.PgErrCode(err) == pgbase.PgErrExclusionViolation {
			return domainModel.ErrEventOverlaps
		}
		return fmt.Errorf("вставка мероприятия %s: %w", uuid.UUID(event.ID), err)
	}

	if err = insertEventSeats(ctx, tx, event); err != nil {
		return err
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит создания мероприятия %s: %w", uuid.UUID(event.ID), err)
	}
	return nil
}

// MarkAsOccupy помечает указанные места как проданные (occupy) и очищает expires_at.
func (r *Repository) MarkAsOccupy(ctx context.Context, seats []domainModel.SeatID) (err error) {
	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.MarkAsOccupy",
		attribute.Int("seats.count", len(seats)),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	if len(seats) == 0 {
		return nil
	}

	seen := make(map[domainModel.SeatID]struct{}, len(seats))
	seatIDs := make([]pgtype.UUID, 0, len(seats))
	for _, s := range seats {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		seatIDs = append(seatIDs, pgbase.ToPGUUID(uuid.UUID(s)))
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции обновления мест в статус occupy: %w", err)
	}
	defer pgbase.TxRollback(ctx, tx)

	const query = `
		UPDATE event_seats
		SET status = 'occupy', expires_at = NULL
		WHERE id = ANY($1)
	`

	tag, err := tx.Exec(ctx, query, seatIDs)
	if err != nil {
		return fmt.Errorf("обновление мест в статус occupy: %w", err)
	}
	if tag.RowsAffected() != int64(len(seatIDs)) {
		return domainModel.ErrNotFound
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит обновления мест в статус occupy: %w", err)
	}
	return nil
}

// Save атомарно сохраняет состояние мероприятия и места (цены, статусы, сроки холда).
func (r *Repository) Save(ctx context.Context, event *domainModel.Event) (err error) {
	if event == nil {
		return fmt.Errorf("%w: мероприятие не передано", domainModel.ErrInvalidValue)
	}

	ctx, span := pgbase.StartSpan(ctx, r.tracer, "postgres.EventRepository.Save",
		attribute.String("event.id", uuid.UUID(event.ID).String()),
		attribute.String("event.status", string(event.Status)),
	)
	defer func() { pgbase.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции сохранения мероприятия: %w", err)
	}
	defer pgbase.TxRollback(ctx, tx)

	// Сериализуем конкурентные сохранения мероприятия (включая отмену с освобождением мест).
	const lockEventQuery = `SELECT id FROM events WHERE id = $1 FOR UPDATE`
	var lockedID pgtype.UUID
	if err = tx.QueryRow(ctx, lockEventQuery, pgbase.ToPGUUID(uuid.UUID(event.ID))).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domainModel.ErrNotFound
		}
		return fmt.Errorf("блокировка мероприятия %s: %w", uuid.UUID(event.ID), err)
	}

	const updateEventQuery = `
		UPDATE events
		SET title = $2,
		    description = $3,
		    starts_at = $4,
		    ends_at = $5,
		    status = $6
		WHERE id = $1
	`

	tag, err := tx.Exec(
		ctx,
		updateEventQuery,
		pgbase.ToPGUUID(uuid.UUID(event.ID)),
		event.Title,
		event.Description,
		event.StartTime,
		event.EndTime(),
		string(event.Status),
	)
	if err != nil {
		if pgbase.PgErrCode(err) == pgbase.PgErrExclusionViolation {
			return domainModel.ErrEventOverlaps
		}
		return fmt.Errorf("обновление мероприятия %s: %w", uuid.UUID(event.ID), err)
	}
	if tag.RowsAffected() == 0 {
		return domainModel.ErrNotFound
	}

	if err = updateEventSeats(ctx, tx, event); err != nil {
		return err
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит сохранения мероприятия %s: %w", uuid.UUID(event.ID), err)
	}
	return nil
}

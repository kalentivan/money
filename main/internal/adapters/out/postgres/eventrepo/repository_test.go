package eventrepo

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	pgbase "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func setupTestTracer(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))

	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)

	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
	})

	return exporter
}

func newMockPool(t *testing.T) pgxmock.PgxPoolIface {
	t.Helper()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	t.Cleanup(func() {
		mock.Close()
	})
	return mock
}

func TestEventRepository_UsesProvidedTracerProvider(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
	})

	mock := newMockPool(t)
	repo := New(mock, tp)
	eventID := domainModel.NewEventID()

	mock.ExpectQuery(`SELECT id, owner_id, title`).
		WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
		WillReturnError(pgx.ErrNoRows)

	_, err := repo.GetByID(context.Background(), eventID)
	require.ErrorIs(t, err, domainModel.ErrNotFound)
	require.NoError(t, mock.ExpectationsWereMet())

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, "postgres.EventRepository.GetByID", spans[0].Name)
}

func TestEventRepository_CreateWithOverlapCheck(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ownerID := domainModel.NewUserID()

	makeEvent := func(t *testing.T) *domainModel.Event {
		t.Helper()
		ev, err := domainModel.NewEvent(ownerID, 2, "Concert", "Desc", now, now.Add(24*time.Hour), 2*time.Hour, 1500)
		require.NoError(t, err)
		return ev
	}

	t.Run("nil event returns ErrEventCannotBeCreated", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		err := repo.CreateWithOverlapCheck(context.Background(), nil)
		require.ErrorIs(t, err, domainModel.ErrEventCannotBeCreated)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("success creates event and seats inside traced span", func(t *testing.T) {
		exporter := setupTestTracer(t)
		mock := newMockPool(t)
		repo := New(mock)
		ev := makeEvent(t)

		parentCtx, parentSpan := otel.Tracer("test").Start(context.Background(), "usecase.CreateEvent")
		traceID := parentSpan.SpanContext().TraceID()

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM users WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(ownerID))))
		mock.ExpectQuery(`SELECT EXISTS`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID)), ev.StartTime, ev.EndTime()).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectExec(`INSERT INTO events`).
			WithArgs(
				pgbase.ToPGUUID(uuid.UUID(ev.ID)),
				pgbase.ToPGUUID(uuid.UUID(ownerID)),
				ev.Title,
				ev.Description,
				ev.StartTime,
				ev.EndTime(),
				string(ev.Status),
			).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`INSERT INTO event_seats`).
			WithArgs(
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
				pgxmock.AnyArg(),
			).
			WillReturnResult(pgxmock.NewResult("INSERT", 2))
		mock.ExpectCommit()

		err := repo.CreateWithOverlapCheck(parentCtx, ev)
		parentSpan.End()

		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())

		spans := exporter.GetSpans()
		require.Len(t, spans, 2)
		require.Equal(t, "postgres.EventRepository.CreateWithOverlapCheck", spans[0].Name)
		require.Equal(t, traceID, spans[0].SpanContext.TraceID())
		require.Equal(t, parentSpan.SpanContext().SpanID(), spans[0].Parent.SpanID())
	})

	t.Run("missing owner returns ErrNotFound", func(t *testing.T) {
		exporter := setupTestTracer(t)
		mock := newMockPool(t)
		repo := New(mock)
		ev := makeEvent(t)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM users WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnError(pgx.ErrNoRows)
		mock.ExpectRollback()

		err := repo.CreateWithOverlapCheck(context.Background(), ev)
		require.ErrorIs(t, err, domainModel.ErrNotFound)
		require.NoError(t, mock.ExpectationsWereMet())

		spans := exporter.GetSpans()
		require.Len(t, spans, 1)
		require.Equal(t, codes.Error, spans[0].Status.Code)
	})

	t.Run("overlap detected by pre-check", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := makeEvent(t)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM users WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(ownerID))))
		mock.ExpectQuery(`SELECT EXISTS`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID)), ev.StartTime, ev.EndTime()).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(true))
		mock.ExpectRollback()

		err := repo.CreateWithOverlapCheck(context.Background(), ev)
		require.ErrorIs(t, err, domainModel.ErrEventOverlaps)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("overlap detected by postgres exclusion constraint 23P01", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := makeEvent(t)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM users WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(ownerID))))
		mock.ExpectQuery(`SELECT EXISTS`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID)), ev.StartTime, ev.EndTime()).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectExec(`INSERT INTO events`).
			WithArgs(
				pgbase.ToPGUUID(uuid.UUID(ev.ID)),
				pgbase.ToPGUUID(uuid.UUID(ownerID)),
				ev.Title,
				ev.Description,
				ev.StartTime,
				ev.EndTime(),
				string(ev.Status),
			).
			WillReturnError(&pgconn.PgError{Code: pgbase.PgErrExclusionViolation, ConstraintName: "events_no_time_overlap"})
		mock.ExpectRollback()

		err := repo.CreateWithOverlapCheck(context.Background(), ev)
		require.ErrorIs(t, err, domainModel.ErrEventOverlaps)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rolls back when seats insert fails", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := makeEvent(t)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM users WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(ownerID))))
		mock.ExpectQuery(`SELECT EXISTS`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID)), ev.StartTime, ev.EndTime()).
			WillReturnRows(pgxmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectExec(`INSERT INTO events`).
			WithArgs(
				pgbase.ToPGUUID(uuid.UUID(ev.ID)),
				pgbase.ToPGUUID(uuid.UUID(ownerID)),
				ev.Title,
				ev.Description,
				ev.StartTime,
				ev.EndTime(),
				string(ev.Status),
			).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`INSERT INTO event_seats`).
			WithArgs(
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(),
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(),
			).
			WillReturnError(errors.New("db write error"))
		mock.ExpectRollback()

		err := repo.CreateWithOverlapCheck(context.Background(), ev)
		require.Error(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestEventRepository_ReadAndUpdateMethods(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	eventID := domainModel.NewEventID()
	ownerID := domainModel.NewUserID()
	seatID := domainModel.NewSeatID()
	bookedUntil := now.Add(10 * time.Minute)

	t.Run("GetByID loads event and seats", func(t *testing.T) {
		exporter := setupTestTracer(t)
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectQuery(`SELECT id, owner_id, title`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
			WillReturnRows(pgxmock.NewRows([]string{"id", "owner_id", "title", "description", "starts_at", "ends_at", "status"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(eventID)), pgbase.ToPGUUID(uuid.UUID(ownerID)), "Jazz", "Desc", now, now.Add(2*time.Hour), "planned"))
		mock.ExpectQuery(`SELECT id, event_id, row_label, seat_number, price, status, expires_at FROM event_seats`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(eventID))}).
			WillReturnRows(pgxmock.NewRows([]string{"id", "event_id", "row_label", "seat_number", "price", "status", "expires_at"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(seatID)), pgbase.ToPGUUID(uuid.UUID(eventID)), "A", int32(1), int32(4500), "booked", pgtype.Timestamptz{Time: bookedUntil, Valid: true}))

		ev, err := repo.GetByID(context.Background(), eventID)
		require.NoError(t, err)
		require.Equal(t, 1, ev.Capacity)
		require.Equal(t, 2*time.Hour, ev.Duration)
		require.Len(t, ev.Seats, 1)
		require.Equal(t, "1", ev.Seats[0].Number)
		require.Equal(t, domainModel.Money(4500), ev.Seats[0].Price)
		require.NotNil(t, ev.Seats[0].BookedUntil)
		require.Equal(t, bookedUntil, *ev.Seats[0].BookedUntil)
		require.NoError(t, mock.ExpectationsWereMet())
		require.Len(t, exporter.GetSpans(), 1)
	})

	t.Run("GetByID returns ErrNotFound", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectQuery(`SELECT id, owner_id, title`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
			WillReturnError(pgx.ErrNoRows)

		ev, err := repo.GetByID(context.Background(), eventID)
		require.ErrorIs(t, err, domainModel.ErrNotFound)
		require.Nil(t, ev)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetActiveAfter applies pagination and returns total", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectQuery("COUNT").
			WithArgs(now, 20, 0).
			WillReturnRows(pgxmock.NewRows([]string{
				"id", "owner_id", "title", "description", "starts_at", "ends_at", "status", "total",
			}).AddRow(
				pgbase.ToPGUUID(uuid.UUID(eventID)), pgbase.ToPGUUID(uuid.UUID(ownerID)),
				"Jazz", "Desc", now, now.Add(2*time.Hour), "planned", int64(3),
			))
		mock.ExpectQuery(`SELECT id, event_id, row_label, seat_number, price, status, expires_at FROM event_seats`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(eventID))}).
			WillReturnRows(pgxmock.NewRows([]string{"id", "event_id", "row_label", "seat_number", "price", "status", "expires_at"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(seatID)), pgbase.ToPGUUID(uuid.UUID(eventID)), "A", int32(1), int32(4500), "free", pgtype.Timestamptz{}))

		events, total, err := repo.GetActiveAfter(context.Background(), now, 20, 0)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		require.Len(t, events, 1)
		require.Len(t, events[0].Seats, 1)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetActiveAfter returns empty slice when none", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectQuery(`SELECT id, owner_id, title`).
			WithArgs(now, 10, 5).
			WillReturnRows(pgxmock.NewRows([]string{
				"id", "owner_id", "title", "description", "starts_at", "ends_at", "status", "total",
			}))
		mock.ExpectQuery(`SELECT COUNT`).
			WithArgs(now).
			WillReturnRows(pgxmock.NewRows([]string{"count"}).AddRow(int64(7)))

		events, total, err := repo.GetActiveAfter(context.Background(), now, 10, 5)
		require.NoError(t, err)
		require.Empty(t, events)
		require.Equal(t, 7, total, "пустая страница не должна обнулять total")
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("GetByOwner loads events and seats", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectQuery(`SELECT id, owner_id, title`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(ownerID))).
			WillReturnRows(pgxmock.NewRows([]string{"id", "owner_id", "title", "description", "starts_at", "ends_at", "status"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(eventID)), pgbase.ToPGUUID(uuid.UUID(ownerID)), "Jazz", "Desc", now, now.Add(2*time.Hour), "planned"))
		mock.ExpectQuery(`SELECT id, event_id, row_label, seat_number, price, status, expires_at FROM event_seats`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(eventID))}).
			WillReturnRows(pgxmock.NewRows([]string{"id", "event_id", "row_label", "seat_number", "price", "status", "expires_at"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(seatID)), pgbase.ToPGUUID(uuid.UUID(eventID)), "A", int32(1), int32(4500), "free", pgtype.Timestamptz{}))

		events, err := repo.GetByOwner(context.Background(), ownerID)
		require.NoError(t, err)
		require.Len(t, events, 1)
		require.Len(t, events[0].Seats, 1)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("MarkAsOccupy updates seats, deduplicates IDs, and handles empty slice", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		require.NoError(t, repo.MarkAsOccupy(context.Background(), nil))

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE event_seats SET status = 'occupy', expires_at = NULL WHERE id = ANY\(\$1\)`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(seatID))}).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectCommit()

		require.NoError(t, repo.MarkAsOccupy(context.Background(), []domainModel.SeatID{seatID, seatID}))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("MarkAsOccupy returns ErrNotFound and rolls back when some seats are missing", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		missingSeatID := domainModel.NewSeatID()

		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE event_seats SET status = 'occupy', expires_at = NULL WHERE id = ANY\(\$1\)`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(seatID)), pgbase.ToPGUUID(uuid.UUID(missingSeatID))}).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectRollback()

		err := repo.MarkAsOccupy(context.Background(), []domainModel.SeatID{seatID, missingSeatID})
		require.ErrorIs(t, err, domainModel.ErrNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Save updates event and seats including statuses", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := &domainModel.Event{
			ID:          eventID,
			OwnerID:     ownerID,
			Title:       "Updated",
			Description: "Desc",
			StartTime:   now,
			Duration:    2 * time.Hour,
			Status:      domainModel.EventStatusCancelled,
			Seats: []*domainModel.Seat{
				{ID: seatID, EventID: eventID, Row: "A", Number: "1", Price: 4500, Status: domainModel.SeatStatusFree},
			},
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM events WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(eventID))))
		mock.ExpectExec(`UPDATE events SET title = \$2`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID)), ev.Title, ev.Description, ev.StartTime, ev.EndTime(), "cancelled").
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectExec(`UPDATE event_seats AS es`).
			WithArgs(
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(),
				pgbase.ToPGUUID(uuid.UUID(eventID)),
			).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectCommit()

		require.NoError(t, repo.Save(context.Background(), ev))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Save returns ErrNotFound when a seat is not updated", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := &domainModel.Event{
			ID:        eventID,
			OwnerID:   ownerID,
			Title:     "Updated",
			StartTime: now,
			Duration:  2 * time.Hour,
			Status:    domainModel.EventStatusPlanned,
			Seats: []*domainModel.Seat{
				{ID: seatID, EventID: eventID, Row: "A", Number: "1", Price: 4500, Status: domainModel.SeatStatusFree},
				{ID: domainModel.NewSeatID(), EventID: eventID, Row: "A", Number: "2", Price: 4500, Status: domainModel.SeatStatusFree},
			},
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM events WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
			WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(pgbase.ToPGUUID(uuid.UUID(eventID))))
		mock.ExpectExec(`UPDATE events SET title = \$2`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID)), ev.Title, ev.Description, ev.StartTime, ev.EndTime(), "planned").
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectExec(`UPDATE event_seats AS es`).
			WithArgs(
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(),
				pgbase.ToPGUUID(uuid.UUID(eventID)),
			).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectRollback()

		err := repo.Save(context.Background(), ev)
		require.ErrorIs(t, err, domainModel.ErrNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Save returns ErrNotFound when event does not exist", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)
		ev := &domainModel.Event{
			ID:        eventID,
			OwnerID:   ownerID,
			Title:     "Missing",
			StartTime: now,
			Duration:  2 * time.Hour,
			Status:    domainModel.EventStatusPlanned,
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id FROM events WHERE id = \$1 FOR UPDATE`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(eventID))).
			WillReturnError(pgx.ErrNoRows)
		mock.ExpectRollback()

		err := repo.Save(context.Background(), ev)
		require.ErrorIs(t, err, domainModel.ErrNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

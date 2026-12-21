//go:build integration

package eventrepo_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres/eventrepo"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

var (
	testPool     *pgxpool.Pool
	testEvents   *eventrepo.Repository
	testExporter *tracetest.InMemoryExporter
)

func migrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	// main/internal/adapters/out/postgres/eventrepo/repository_integration_test.go -> main/infra/postgres/migrations
	mainRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", ".."))
	return filepath.Join(mainRoot, "infra", "postgres", "migrations")
}

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	testExporter = tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(testExporter))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	migDir := migrationsDir()
	initScripts := []string{
		filepath.Join(migDir, "0001_schema.up.sql"),
		filepath.Join(migDir, "0002_seed.up.sql"),
	}

	// In-memory PostgreSQL-контейнер: PGDATA в tmpfs (RAM) и отключённый fsync для скорости тестов.
	pgContainer, err := tcpostgres.Run(
		ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("ticketing_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.WithInitScripts(initScripts...),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithEnv(map[string]string{
			"POSTGRES_INITDB_ARGS": "--no-sync",
		}),
		testcontainers.WithTmpfs(map[string]string{
			"/var/lib/postgresql/data": "rw,size=256m",
		}),
		testcontainers.CustomizeRequest(testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				// docker-entrypoint.sh сам добавляет "postgres", если аргументы начинаются с "-".
				Cmd: []string{
					"-c", "fsync=off",
					"-c", "synchronous_commit=off",
					"-c", "full_page_writes=off",
				},
			},
		}),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start in-memory postgres container: %v\n", err)
		os.Exit(1)
	}

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	testPool, err = pgadapter.NewPool(ctx, pgadapter.Config{
		DSN:            dsn,
		MaxConns:       30,
		TracerProvider: tp,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "create pgx pool: %v\n", err)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	testEvents = eventrepo.New(testPool, tp)

	code := m.Run()

	testPool.Close()
	_ = testcontainers.TerminateContainer(pgContainer)
	os.Exit(code)
}

func insertOrganizer(t *testing.T, name string) domainModel.UserID {
	t.Helper()
	id := domainModel.NewUserID()
	_, err := testPool.Exec(
		context.Background(),
		`INSERT INTO users (id, name, role) VALUES ($1, $2, 'owner')`,
		uuid.UUID(id).String(), name,
	)
	require.NoError(t, err)
	return id
}

func TestIntegration_EventRepository_CreateAndOverlapCheck(t *testing.T) {
	ctx := context.Background()
	owner1 := insertOrganizer(t, "Org Overlap 1")
	owner2 := insertOrganizer(t, "Org Overlap 2")

	baseStart := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)

	ev1, err := domainModel.NewEvent(owner1, 12, "Jazz Night", "Quartet", baseStart.Add(-48*time.Hour), baseStart, 2*time.Hour, 2500)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, ev1))

	// Пересекающееся мероприятие того же организатора -> ErrEventOverlaps.
	overlapping, err := domainModel.NewEvent(owner1, 5, "Overlap", "Desc", baseStart.Add(-48*time.Hour), baseStart.Add(time.Hour), 2*time.Hour, 1000)
	require.NoError(t, err)
	err = testEvents.CreateWithOverlapCheck(ctx, overlapping)
	require.ErrorIs(t, err, domainModel.ErrEventOverlaps)

	// Встык [baseStart+2h, baseStart+4h) -> разрешено.
	backToBack, err := domainModel.NewEvent(owner1, 5, "Afterparty", "Desc", baseStart.Add(-48*time.Hour), baseStart.Add(2*time.Hour), 2*time.Hour, 1500)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, backToBack))

	// Другой организатор в то же время -> разрешено.
	otherOwnerEv, err := domainModel.NewEvent(owner2, 5, "Standup", "Desc", baseStart.Add(-48*time.Hour), baseStart, 2*time.Hour, 2000)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, otherOwnerEv))

	// Несуществующий организатор -> ErrNotFound.
	ghostEv, err := domainModel.NewEvent(domainModel.NewUserID(), 5, "Ghost", "Desc", baseStart.Add(-48*time.Hour), baseStart, 2*time.Hour, 1000)
	require.NoError(t, err)
	err = testEvents.CreateWithOverlapCheck(ctx, ghostEv)
	require.ErrorIs(t, err, domainModel.ErrNotFound)

	// Проверяем загрузку мероприятия и порядок мест (A1..A10, B1..B2).
	loaded, err := testEvents.GetByID(ctx, ev1.ID)
	require.NoError(t, err)
	require.Equal(t, ev1.Title, loaded.Title)
	require.Equal(t, 12, loaded.Capacity)
	require.Len(t, loaded.Seats, 12)
	require.Equal(t, "A", loaded.Seats[0].Row)
	require.Equal(t, "1", loaded.Seats[0].Number)
	require.Equal(t, "B", loaded.Seats[10].Row)
	require.Equal(t, "1", loaded.Seats[10].Number)
}

func TestIntegration_EventRepository_ConcurrentOverlapCheck(t *testing.T) {
	ctx := context.Background()
	owner := insertOrganizer(t, "Org Concurrent")
	start := time.Now().UTC().Add(120 * time.Hour).Truncate(time.Second)

	const goroutines = 10
	barrier := make(chan struct{})
	var (
		wg       sync.WaitGroup
		created  atomic.Int32
		overlaps atomic.Int32
		otherErr atomic.Int32
	)

	for i := range goroutines {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ev, err := domainModel.NewEvent(
				owner, 3, fmt.Sprintf("Race %d", idx), "desc",
				start.Add(-48*time.Hour), start, 2*time.Hour, 1000,
			)
			if err != nil {
				otherErr.Add(1)
				return
			}
			<-barrier
			err = testEvents.CreateWithOverlapCheck(ctx, ev)
			switch {
			case err == nil:
				created.Add(1)
			case errors.Is(err, domainModel.ErrEventOverlaps):
				overlaps.Add(1)
			default:
				otherErr.Add(1)
			}
		}(i)
	}

	close(barrier)
	wg.Wait()

	require.Equal(t, int32(1), created.Load(), "должно создаться ровно одно мероприятие")
	require.Equal(t, int32(goroutines-1), overlaps.Load(), "остальные должны получить ErrEventOverlaps")
	require.Equal(t, int32(0), otherErr.Load())
}

func TestIntegration_EventRepository_QueriesMarkAsOccupyAndSave(t *testing.T) {
	ctx := context.Background()
	owner := insertOrganizer(t, "Org Lifecycle")

	now := time.Now().UTC().Truncate(time.Second)
	evFuture, err := domainModel.NewEvent(owner, 4, "Future Show", "Desc", now, now.Add(96*time.Hour), 2*time.Hour, 3000)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, evFuture))

	evLater, err := domainModel.NewEvent(owner, 2, "Later Show", "Desc", now, now.Add(144*time.Hour), 2*time.Hour, 3500)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, evLater))

	// GetByOwner возвращает оба мероприятия организатора.
	byOwner, err := testEvents.GetByOwner(ctx, owner)
	require.NoError(t, err)
	require.Len(t, byOwner, 2)

	// MarkAsOccupy переводит места в occupy и очищает expires_at.
	_, err = testPool.Exec(
		ctx,
		`UPDATE event_seats SET status = 'booked', expires_at = now() + interval '10 minutes' WHERE id = $1`,
		uuid.UUID(evFuture.Seats[0].ID).String(),
	)
	require.NoError(t, err)

	require.NoError(t, testEvents.MarkAsOccupy(ctx, []domainModel.SeatID{evFuture.Seats[0].ID, evFuture.Seats[1].ID}))

	// Частичное совпадение: если хотя бы одного места нет, транзакция откатывается.
	err = testEvents.MarkAsOccupy(ctx, []domainModel.SeatID{evFuture.Seats[2].ID, domainModel.NewSeatID()})
	require.ErrorIs(t, err, domainModel.ErrNotFound)

	afterOccupy, err := testEvents.GetByID(ctx, evFuture.ID)
	require.NoError(t, err)
	require.Equal(t, domainModel.SeatStatusOccupy, afterOccupy.Seats[0].Status)
	require.Nil(t, afterOccupy.Seats[0].BookedUntil)
	require.Equal(t, domainModel.SeatStatusOccupy, afterOccupy.Seats[1].Status)
	require.Equal(t, domainModel.SeatStatusFree, afterOccupy.Seats[2].Status)

	// Save сохраняет места целиком: освобождённые в домене места освобождаются и в БД.
	released := *afterOccupy
	releasedSeats := make([]*domainModel.Seat, len(afterOccupy.Seats))
	for i, s := range afterOccupy.Seats {
		seatCopy := *s
		seatCopy.Status = domainModel.SeatStatusFree
		seatCopy.BookedUntil = nil
		releasedSeats[i] = &seatCopy
	}
	released.Seats = releasedSeats
	require.NoError(t, testEvents.Save(ctx, &released))

	afterSave, err := testEvents.GetByID(ctx, evFuture.ID)
	require.NoError(t, err)
	for _, s := range afterSave.Seats {
		require.Equal(t, domainModel.SeatStatusFree, s.Status)
		require.Nil(t, s.BookedUntil)
	}

	// Cancel + Save скрывает мероприятие из GetActiveAfter и освобождает места.
	require.NoError(t, afterOccupy.Cancel(now))
	afterOccupy.ReleaseSeats()
	require.NoError(t, testEvents.Save(ctx, afterOccupy))

	afterCancel, err := testEvents.GetByID(ctx, evFuture.ID)
	require.NoError(t, err)
	require.Equal(t, domainModel.EventStatusCancelled, afterCancel.Status)
	for _, s := range afterCancel.Seats {
		require.Equal(t, domainModel.SeatStatusFree, s.Status)
		require.Nil(t, s.BookedUntil)
	}

	active, total, err := testEvents.GetActiveAfter(ctx, now.Add(90*time.Hour), 20, 0)
	require.NoError(t, err)
	require.Equal(t, len(active), total, "первая страница афиши содержит все подходящие мероприятия")
	var foundCancelled, foundLater bool
	for _, ev := range active {
		if ev.ID == evFuture.ID {
			foundCancelled = true
		}
		if ev.ID == evLater.ID {
			foundLater = true
		}
	}
	require.False(t, foundCancelled, "отменённое мероприятие не должно попадать в афишу")
	require.True(t, foundLater, "запланированное будущее мероприятие должно попадать в афишу")

	// После отмены evFuture на то же время можно создать новое мероприятие.
	replacement, err := domainModel.NewEvent(owner, 3, "Replacement", "Desc", now, now.Add(96*time.Hour), 2*time.Hour, 2000)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(ctx, replacement))
}

func TestIntegration_EventRepository_OpenTelemetryTracing(t *testing.T) {
	ctx := context.Background()
	owner := insertOrganizer(t, "Org OTel")
	start := time.Now().UTC().Add(180 * time.Hour).Truncate(time.Second)

	testExporter.Reset()

	tracedCtx, rootSpan := otel.Tracer("integration-test").Start(ctx, "http.CreateAndGetEvent")
	traceID := rootSpan.SpanContext().TraceID()

	ev, err := domainModel.NewEvent(owner, 3, "Traced Concert", "Desc", start.Add(-48*time.Hour), start, 2*time.Hour, 1800)
	require.NoError(t, err)
	require.NoError(t, testEvents.CreateWithOverlapCheck(tracedCtx, ev))

	loaded, err := testEvents.GetByID(tracedCtx, ev.ID)
	require.NoError(t, err)
	require.Equal(t, ev.ID, loaded.ID)
	rootSpan.End()

	spans := testExporter.GetSpans()
	var foundCreateSpan, foundGetSpan, foundSQLSpan bool
	for _, s := range spans {
		if s.SpanContext.TraceID() != traceID {
			continue
		}
		switch s.Name {
		case "postgres.EventRepository.CreateWithOverlapCheck":
			foundCreateSpan = true
		case "postgres.EventRepository.GetByID":
			foundGetSpan = true
		}
		if s.InstrumentationScope.Name == "github.com/exaring/otelpgx" {
			foundSQLSpan = true
		}
	}

	require.True(t, foundCreateSpan, "ожидался спан EventRepository.CreateWithOverlapCheck с общим TraceID")
	require.True(t, foundGetSpan, "ожидался спан EventRepository.GetByID с общим TraceID")
	require.True(t, foundSQLSpan, "ожидался SQL-спан otelpgx с общим TraceID")
}

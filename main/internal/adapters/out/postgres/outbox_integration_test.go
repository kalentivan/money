//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
)

var outboxTestPool *pgxpool.Pool

func outboxMigrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	// main/internal/adapters/out/postgres/outbox_integration_test.go -> main/infra/postgres/migrations
	mainRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
	return filepath.Join(mainRoot, "infra", "postgres", "migrations")
}

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	migDir := outboxMigrationsDir()
	container, err := tcpostgres.Run(
		ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("outbox_test"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.WithInitScripts(filepath.Join(migDir, "0001_schema.up.sql")),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithEnv(map[string]string{"POSTGRES_INITDB_ARGS": "--no-sync"}),
		testcontainers.WithTmpfs(map[string]string{"/var/lib/postgresql/data": "rw,size=256m"}),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start postgres container: %v\n", err)
		os.Exit(1)
	}

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		_ = testcontainers.TerminateContainer(container)
		os.Exit(1)
	}

	outboxTestPool, err = pgadapter.NewPool(ctx, pgadapter.Config{DSN: dsn, MaxConns: 10})
	if err != nil {
		fmt.Fprintf(os.Stderr, "create pgx pool: %v\n", err)
		_ = testcontainers.TerminateContainer(container)
		os.Exit(1)
	}

	code := m.Run()
	outboxTestPool.Close()
	_ = testcontainers.TerminateContainer(container)
	os.Exit(code)
}

func resetOutbox(t *testing.T) {
	t.Helper()
	_, err := outboxTestPool.Exec(context.Background(), `TRUNCATE outbox RESTART IDENTITY`)
	require.NoError(t, err)
}

// dbNow берёт время из той же БД, куда вставляются строки: это исключает
// рассинхрон часов и преобразования таймзон между тестом и pgx.
func dbNow(t *testing.T) time.Time {
	t.Helper()
	var now time.Time
	err := outboxTestPool.QueryRow(context.Background(), `SELECT now()`).Scan(&now)
	require.NoError(t, err)
	return now.UTC().Truncate(time.Second)
}

func insertOutboxRow(t *testing.T, messageType string, availableAt time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	err := outboxTestPool.QueryRow(ctx, `
		INSERT INTO outbox (message_id, message_type, payload, available_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`, uuid.New().String(), messageType, []byte(`{"ok":true}`), availableAt).Scan(&id)
	require.NoError(t, err)
	return id
}

func TestIntegration_ClaimOutboxBatch_AvailableAtFilter(t *testing.T) {
	ctx := context.Background()
	resetOutbox(t)
	now := dbNow(t)
	readyID := insertOutboxRow(t, "booking.created", now.Add(-time.Minute))
	futureID := insertOutboxRow(t, "booking.cancelled", now.Add(time.Hour))

	var directCount int
	require.NoError(t, outboxTestPool.QueryRow(ctx,
		`SELECT count(*) FROM outbox WHERE available_at <= $1`, now,
	).Scan(&directCount))
	var directCountTyped int
	require.NoError(t, outboxTestPool.QueryRow(ctx,
		`SELECT count(*) FROM outbox WHERE available_at <= $1`, pgadapter.ToPGTimestamptz(&now),
	).Scan(&directCountTyped))
	t.Logf("DEBUG now=%s directCount=%d directCountTyped=%d", now, directCount, directCountTyped)

	inlineRows, err := outboxTestPool.Query(ctx, `
		SELECT id, message_id, message_type, payload, created_at, available_at, attempts
		FROM outbox
		WHERE published_at IS NULL AND available_at <= $1
		ORDER BY available_at, id
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`, pgadapter.ToPGTimestamptz(&now), 10)
	require.NoError(t, err)
	inlineCount := 0
	for inlineRows.Next() {
		var id int64
		var msgID pgtype.UUID
		var eventType string
		var payload []byte
		var createdAt, availableAt time.Time
		var attempts int32
		require.NoError(t, inlineRows.Scan(&id, &msgID, &eventType, &payload, &createdAt, &availableAt, &attempts))
		inlineCount++
	}
	inlineRows.Close()
	t.Logf("DEBUG inlineCount=%d", inlineCount)

	rows, err := pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, now, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, readyID, rows[0].ID)
	require.Equal(t, "booking.created", rows[0].EventType)
	require.Equal(t, int32(0), rows[0].Attempts)

	rows, err = pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, now.Add(2*time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, futureID, rows[0].ID)
}

func TestIntegration_ClaimOutboxBatch_SkipLocked(t *testing.T) {
	ctx := context.Background()
	resetOutbox(t)
	now := dbNow(t)
	id := insertOutboxRow(t, "booking.pay.request", now.Add(-time.Minute))

	lockTx, err := outboxTestPool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = lockTx.Rollback(ctx) }()

	_, err = lockTx.Exec(ctx, `SELECT id FROM outbox WHERE id = $1 FOR UPDATE`, id)
	require.NoError(t, err)

	rows, err := pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, now, 10)
	require.NoError(t, err)
	require.Empty(t, rows, "заблокированная строка должна быть пропущена")

	require.NoError(t, lockTx.Rollback(ctx))
	rows, err = pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, now, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, id, rows[0].ID)
}

func TestIntegration_MarkOutboxPublished_Idempotent(t *testing.T) {
	ctx := context.Background()
	resetOutbox(t)
	now := dbNow(t)
	id := insertOutboxRow(t, "booking.pay.confirmed", now.Add(-time.Minute))

	require.NoError(t, pgadapter.MarkOutboxPublished(ctx, outboxTestPool, id, now))
	require.NoError(t, pgadapter.MarkOutboxPublished(ctx, outboxTestPool, id, now.Add(time.Minute)))

	var attempts int32
	var publishedAt time.Time
	err := outboxTestPool.QueryRow(ctx,
		`SELECT attempts, published_at FROM outbox WHERE id = $1`, id,
	).Scan(&attempts, &publishedAt)
	require.NoError(t, err)
	require.Equal(t, int32(1), attempts)
	require.Equal(t, now, publishedAt.UTC())

	rows, err := pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, now.Add(time.Hour), 10)
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestIntegration_MarkOutboxFailed_Reschedules(t *testing.T) {
	ctx := context.Background()
	resetOutbox(t)
	now := dbNow(t)
	next := now.Add(5 * time.Second)
	id := insertOutboxRow(t, "booking.refund.request", now.Add(-time.Minute))

	require.NoError(t, pgadapter.MarkOutboxFailed(ctx, outboxTestPool, id, next))

	var attempts int32
	var availableAt time.Time
	var publishedAt *time.Time
	err := outboxTestPool.QueryRow(ctx,
		`SELECT attempts, available_at, published_at FROM outbox WHERE id = $1`, id,
	).Scan(&attempts, &availableAt, &publishedAt)
	require.NoError(t, err)
	require.Equal(t, int32(1), attempts)
	require.Equal(t, next, availableAt.UTC())
	require.Nil(t, publishedAt)

	rows, err := pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, next.Add(-time.Second), 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = pgadapter.ClaimOutboxBatch(ctx, outboxTestPool, next, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
}

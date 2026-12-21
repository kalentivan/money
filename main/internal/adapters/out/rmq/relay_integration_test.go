//go:build integration

package rmq_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcrabbitmq "github.com/testcontainers/testcontainers-go/modules/rabbitmq"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/rmq"
)

var (
	relayTestPool   *pgxpool.Pool
	relayTestRMQURL string
)

func relayMigrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	// main/internal/adapters/out/rmq/relay_integration_test.go -> main/infra/postgres/migrations
	mainRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
	return filepath.Join(mainRoot, "infra", "postgres", "migrations")
}

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	migDir := relayMigrationsDir()
	pgContainer, err := tcpostgres.Run(
		ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("relay_test"),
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

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	rmqContainer, err := tcrabbitmq.Run(ctx, "rabbitmq:4-management-alpine")
	if err != nil {
		fmt.Fprintf(os.Stderr, "start rabbitmq container: %v\n", err)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	relayTestRMQURL, err = rmqContainer.AmqpURL(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rabbitmq amqp url: %v\n", err)
		_ = testcontainers.TerminateContainer(rmqContainer)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	relayTestPool, err = pgadapter.NewPool(ctx, pgadapter.Config{DSN: dsn, MaxConns: 10})
	if err != nil {
		fmt.Fprintf(os.Stderr, "create pgx pool: %v\n", err)
		_ = testcontainers.TerminateContainer(rmqContainer)
		_ = testcontainers.TerminateContainer(pgContainer)
		os.Exit(1)
	}

	code := m.Run()
	relayTestPool.Close()
	_ = testcontainers.TerminateContainer(rmqContainer)
	_ = testcontainers.TerminateContainer(pgContainer)
	os.Exit(code)
}

func relayDBNow(t *testing.T) time.Time {
	t.Helper()
	var now time.Time
	err := relayTestPool.QueryRow(context.Background(), `SELECT now()`).Scan(&now)
	require.NoError(t, err)
	return now.UTC().Truncate(time.Second)
}

func insertRelayOutbox(t *testing.T, eventType string, now time.Time) (int64, string) {
	t.Helper()
	ctx := context.Background()
	messageID := uuid.New().String()
	var id int64
	err := relayTestPool.QueryRow(ctx, `
		INSERT INTO outbox (message_id, message_type, payload, available_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`, messageID, eventType, []byte(`{"booking_id":"b1"}`), now.Add(-time.Minute)).Scan(&id)
	require.NoError(t, err)
	return id, messageID
}

func newRelayTestChannel(t *testing.T) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(relayTestRMQURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ch, err := conn.Channel()
	require.NoError(t, err)
	t.Cleanup(func() { _ = ch.Close() })
	return ch
}

func TestIntegration_Relay_PublishesOutboxAndMarks(t *testing.T) {
	ctx := context.Background()
	now := relayDBNow(t)
	exchange := "outbox-relay-it"
	queue := "outbox-relay-it-queue"

	ch := newRelayTestChannel(t)
	require.NoError(t, ch.ExchangeDeclare(exchange, "topic", true, false, false, false, nil))
	_, err := ch.QueueDeclare(queue, true, false, false, false, nil)
	require.NoError(t, err)
	require.NoError(t, ch.QueueBind(queue, "#", exchange, false, nil))

	firstID, firstMessageID := insertRelayOutbox(t, "booking.created", now)
	secondID, secondMessageID := insertRelayOutbox(t, "booking.cancelled", now)

	deliveries, err := ch.Consume(queue, "outbox-relay-it-consumer", true, false, false, false, nil)
	require.NoError(t, err)

	relay, err := rmq.NewRelay(relayTestPool, ch, rmq.Config{
		Exchange:       exchange,
		BatchSize:      10,
		BaseBackoff:    time.Second,
		MaxBackoff:     time.Minute,
		PublishTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	require.NoError(t, relay.RunOnce(ctx))

	want := map[string]string{
		firstMessageID:  "booking.created",
		secondMessageID: "booking.cancelled",
	}
	for i := 0; i < len(want); i++ {
		select {
		case delivery := <-deliveries:
			eventType, ok := want[delivery.MessageId]
			require.True(t, ok, "неожиданный message_id %q", delivery.MessageId)
			require.Equal(t, eventType, delivery.RoutingKey)
			require.JSONEq(t, `{"booking_id":"b1"}`, string(delivery.Body))
			delete(want, delivery.MessageId)
		case <-time.After(5 * time.Second):
			t.Fatal("сообщение не доставлено в очередь")
		}
	}
	require.Empty(t, want)

	for _, id := range []int64{firstID, secondID} {
		var attempts int32
		var publishedAt time.Time
		err := relayTestPool.QueryRow(ctx,
			`SELECT attempts, published_at FROM outbox WHERE id = $1`, id,
		).Scan(&attempts, &publishedAt)
		require.NoError(t, err)
		require.Equal(t, int32(1), attempts)
		require.False(t, publishedAt.IsZero())
	}

	require.NoError(t, relay.RunOnce(ctx))
	delivery, ok, err := ch.Get(queue, true)
	require.NoError(t, err)
	require.False(t, ok, "повторный проход не должен публиковать уже отправленные события")
	_ = delivery
}

func TestIntegration_Relay_PublishFailureReschedules(t *testing.T) {
	ctx := context.Background()
	now := relayDBNow(t)
	exchange := "outbox-relay-it"

	id, _ := insertRelayOutbox(t, "booking.refund.request", now)

	closedConn, err := amqp.Dial(relayTestRMQURL)
	require.NoError(t, err)
	closedCh, err := closedConn.Channel()
	require.NoError(t, err)
	require.NoError(t, closedCh.Close())
	require.NoError(t, closedConn.Close())

	relay, err := rmq.NewRelay(relayTestPool, closedCh, rmq.Config{
		Exchange:       exchange,
		BatchSize:      10,
		BaseBackoff:    time.Second,
		MaxBackoff:     time.Minute,
		PublishTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	require.NoError(t, relay.RunOnce(ctx))

	var attempts int32
	var availableAt time.Time
	var publishedAt *time.Time
	err = relayTestPool.QueryRow(ctx,
		`SELECT attempts, available_at, published_at FROM outbox WHERE id = $1`, id,
	).Scan(&attempts, &availableAt, &publishedAt)
	require.NoError(t, err)
	require.Equal(t, int32(1), attempts)
	require.True(t, availableAt.After(now))
	require.Nil(t, publishedAt)
}

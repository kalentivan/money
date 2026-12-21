//go:build integration

package bookingrepo_test

import (
	"context"
	"encoding/json"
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
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres/bookingrepo"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

var (
	testPool     *pgxpool.Pool
	testBookings *bookingrepo.Repository
	testExporter *tracetest.InMemoryExporter
)

func migrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	// main/internal/adapters/out/postgres/bookingrepo/repository_integration_test.go -> main/infra/postgres/migrations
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
		filepath.Join(migDir, "0003_booking_promo.up.sql"),
	}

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

	testBookings = bookingrepo.New(testPool, tp)

	code := m.Run()
	testPool.Close()
	_ = testcontainers.TerminateContainer(pgContainer)
	os.Exit(code)
}

func insertUser(t *testing.T, name, role string) domainModel.UserID {
	t.Helper()
	id := domainModel.NewUserID()
	_, err := testPool.Exec(context.Background(), `INSERT INTO users (id, name, role) VALUES ($1, $2, $3)`, uuid.UUID(id).String(), name, role)
	require.NoError(t, err)
	return id
}

func insertEventWithSeats(t *testing.T, owner domainModel.UserID, seatCount int, start time.Time) (domainModel.EventID, []domainModel.Seat) {
	t.Helper()
	eventID := domainModel.NewEventID()
	_, err := testPool.Exec(context.Background(), `
		INSERT INTO events (id, owner_id, title, description, starts_at, ends_at, status)
		VALUES ($1,$2,$3,$4,$5,$6,'planned')
	`, uuid.UUID(eventID).String(), uuid.UUID(owner).String(), "Concert", "desc", start, start.Add(2*time.Hour))
	require.NoError(t, err)

	seats := make([]domainModel.Seat, 0, seatCount)
	for i := 0; i < seatCount; i++ {
		seatID := domainModel.NewSeatID()
		row := "A"
		num := i + 1
		_, err := testPool.Exec(context.Background(), `
			INSERT INTO event_seats (id, event_id, row_label, seat_number, price, status, expires_at)
			VALUES ($1,$2,$3,$4,$5,'free',NULL)
		`, uuid.UUID(seatID).String(), uuid.UUID(eventID).String(), row, num, 1000)
		require.NoError(t, err)
		seats = append(seats, domainModel.Seat{
			ID: seatID, EventID: eventID, Row: row, Number: fmt.Sprintf("%d", num), Price: 1000, Status: domainModel.SeatStatusFree,
		})
	}
	return eventID, seats
}

func mustBooking(t *testing.T, userID domainModel.UserID, eventID domainModel.EventID, seats []domainModel.Seat, now time.Time) *domainModel.Booking {
	t.Helper()
	b, err := domainModel.NewBooking(userID, eventID, seats, now)
	require.NoError(t, err)
	return b
}

func outboxPayload(t *testing.T, bookingID domainModel.BookingID) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{"booking_id": uuid.UUID(bookingID).String()})
	require.NoError(t, err)
	return b
}

func TestIntegration_BookingRepository_CreateWithOutbox_Atomic(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-1", "owner")
	buyer := insertUser(t, "buyer-1", "client")
	start := time.Now().UTC().Add(72 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 2, start)
	now := time.Now().UTC().Truncate(time.Second)

	booking := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
	outbox := ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, booking.ID), now)

	require.NoError(t, testBookings.CreateWithOutbox(ctx, booking, outbox))

	got, err := testBookings.GetByID(ctx, booking.ID)
	require.NoError(t, err)
	require.Equal(t, booking.ID, got.ID)
	require.Len(t, got.Seats, 1)
	require.Equal(t, domainModel.BookingStatusPending, got.Status)

	var outboxCount int
	err = testPool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox WHERE message_id = $1`, uuid.UUID(outbox.ID).String()).Scan(&outboxCount)
	require.NoError(t, err)
	require.Equal(t, 1, outboxCount)

	var seatStatus string
	err = testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id = $1`, uuid.UUID(seats[0].ID).String()).Scan(&seatStatus)
	require.NoError(t, err)
	require.Equal(t, "booked", seatStatus)
}

func TestIntegration_BookingRepository_ConcurrentCreate_OneWinner(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-race", "owner")
	start := time.Now().UTC().Add(96 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 1, start)
	now := time.Now().UTC().Truncate(time.Second)

	const workers = 50
	var wg sync.WaitGroup
	var success atomic.Int32
	var failed atomic.Int32
	barrier := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			buyer := insertUser(t, fmt.Sprintf("race-buyer-%d", i), "client")
			booking := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
			outbox := ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, booking.ID), now)
			<-barrier
			err := testBookings.CreateWithOutbox(ctx, booking, outbox)
			if err == nil {
				success.Add(1)
				return
			}
			failed.Add(1)
		}(i)
	}

	close(barrier)
	wg.Wait()

	require.Equal(t, int32(1), success.Load())
	require.Equal(t, int32(workers-1), failed.Load())

	var orderCount int
	err := testPool.QueryRow(ctx, `SELECT COUNT(*) FROM order_items WHERE seat_id = $1`, uuid.UUID(seats[0].ID).String()).Scan(&orderCount)
	require.NoError(t, err)
	require.Equal(t, 1, orderCount)
}

func TestIntegration_BookingRepository_CreateWithOutbox_RollbackLeavesNoOutbox(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-rollback", "owner")
	buyer := insertUser(t, "buyer-rollback", "client")
	start := time.Now().UTC().Add(80 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 2, start)
	now := time.Now().UTC().Truncate(time.Second)

	// Первая бронь занимает seat[0] и фиксирует outbox.
	first := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
	firstOutbox := ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, first.ID), now)
	require.NoError(t, testBookings.CreateWithOutbox(ctx, first, firstOutbox))

	// Вторая бронь пытается использовать тот же outbox message_id (конфликт unique в outbox).
	// Ошибка должна откатить всю транзакцию: ни заказа, ни холда на seat[1], ни дубля outbox.
	buyer2 := insertUser(t, "buyer-rollback-2", "client")
	second := mustBooking(t, buyer2, eventID, []domainModel.Seat{seats[1]}, now)
	dupOutbox := ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, second.ID), now)
	// Подменяем ID, чтобы совпал с уже записанным outbox.message_id.
	dupOutbox.ID = firstOutbox.ID

	err := testBookings.CreateWithOutbox(ctx, second, dupOutbox)
	require.Error(t, err)

	var orderCount int
	require.NoError(t, testPool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE id = $1`, uuid.UUID(second.ID).String()).Scan(&orderCount))
	require.Equal(t, 0, orderCount)

	var seatStatus string
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id = $1`, uuid.UUID(seats[1].ID).String()).Scan(&seatStatus))
	require.Equal(t, "free", seatStatus)

	var outboxCount int
	require.NoError(t, testPool.QueryRow(ctx, `SELECT COUNT(*) FROM outbox WHERE message_id = $1`, uuid.UUID(firstOutbox.ID).String()).Scan(&outboxCount))
	require.Equal(t, 1, outboxCount)
}

func TestIntegration_BookingRepository_CancelWithOutbox_ReleasesOnlyOwnSeats(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-cancel", "owner")
	buyer1 := insertUser(t, "buyer-cancel-1", "client")
	buyer2 := insertUser(t, "buyer-cancel-2", "client")
	start := time.Now().UTC().Add(100 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 2, start)
	now := time.Now().UTC().Truncate(time.Second)

	b1 := mustBooking(t, buyer1, eventID, []domainModel.Seat{seats[0]}, now)
	b2 := mustBooking(t, buyer2, eventID, []domainModel.Seat{seats[1]}, now)
	require.NoError(t, testBookings.CreateWithOutbox(ctx, b1, ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, b1.ID), now)))
	require.NoError(t, testBookings.CreateWithOutbox(ctx, b2, ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, b2.ID), now)))

	require.NoError(t, b1.Cancel())
	cancelOutbox := ports.NewOutboxAt(ports.OutboxBookingCancelled, outboxPayload(t, b1.ID), now)
	require.NoError(t, testBookings.CancelWithOutbox(ctx, b1, cancelOutbox))

	var s1, s2 string
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, uuid.UUID(seats[0].ID).String()).Scan(&s1))
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, uuid.UUID(seats[1].ID).String()).Scan(&s2))
	require.Equal(t, "free", s1)
	require.Equal(t, "booked", s2)
}

func TestIntegration_BookingRepository_SavePaymentResult_IdempotentNoSecondTicket(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-pay", "owner")
	buyer := insertUser(t, "buyer-pay", "client")
	start := time.Now().UTC().Add(110 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 1, start)
	now := time.Now().UTC().Truncate(time.Second)

	booking := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
	require.NoError(t, testBookings.CreateWithOutbox(ctx, booking, ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, booking.ID), now)))

	require.NoError(t, booking.Pay(now.Add(time.Minute)))
	ticket := &domainModel.Ticket{ID: domainModel.NewTicketID(), SeatID: seats[0].ID, Status: domainModel.TicketStatusValid}
	msg := ports.NewInboxMessage(ports.ConsumerConfirmPayment, uuid.New())
	outbox := ports.NewOutboxAt(ports.OutboxBookingPayConfirmed, outboxPayload(t, booking.ID), now.Add(time.Minute))

	require.NoError(t, testBookings.SavePaymentResultWithOutbox(ctx, msg, booking, []*domainModel.Ticket{ticket}, outbox))

	// Повторная доставка того же сообщения.
	err := testBookings.SavePaymentResultWithOutbox(ctx, msg, booking, []*domainModel.Ticket{ticket}, outbox)
	require.ErrorIs(t, err, ports.ErrAlreadyProcessed)

	tickets, err := testBookings.GetTicketsByBookingID(ctx, booking.ID)
	require.NoError(t, err)
	require.Len(t, tickets, 1)

	var seatStatus string
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, uuid.UUID(seats[0].ID).String()).Scan(&seatStatus))
	require.Equal(t, "occupy", seatStatus)
}

func TestIntegration_BookingRepository_ReleaseExpiredPendingBookings(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-expire", "owner")
	buyer := insertUser(t, "buyer-expire", "client")
	start := time.Now().UTC().Add(120 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 1, start)
	now := time.Now().UTC().Truncate(time.Second)

	booking := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
	require.NoError(t, testBookings.CreateWithOutbox(ctx, booking, ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, booking.ID), now)))

	// Ещё не истекла.
	expired, err := testBookings.GetExpiredPendingBookings(ctx, now.Add(5*time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, expired)

	// Истекла (граница ExpiresAt уже считается истёкшей).
	expired, err = testBookings.GetExpiredPendingBookings(ctx, booking.ExpiresAt, 10)
	require.NoError(t, err)
	require.Len(t, expired, 1)
	require.Equal(t, booking.ID, expired[0].ID)

	require.NoError(t, testBookings.Release(ctx, booking.ID))

	got, err := testBookings.GetByID(ctx, booking.ID)
	require.NoError(t, err)
	require.Equal(t, domainModel.BookingStatusFailed, got.Status)

	var seatStatus string
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, uuid.UUID(seats[0].ID).String()).Scan(&seatStatus))
	require.Equal(t, "free", seatStatus)
}

func TestIntegration_BookingRepository_ConfirmRefundWithOutbox_Idempotent(t *testing.T) {
	ctx := context.Background()
	owner := insertUser(t, "owner-refund", "owner")
	buyer := insertUser(t, "buyer-refund", "client")
	start := time.Now().UTC().Add(130 * time.Hour).Truncate(time.Second)
	eventID, seats := insertEventWithSeats(t, owner, 1, start)
	now := time.Now().UTC().Truncate(time.Second)

	booking := mustBooking(t, buyer, eventID, []domainModel.Seat{seats[0]}, now)
	require.NoError(t, testBookings.CreateWithOutbox(ctx, booking, ports.NewOutboxAt(ports.OutboxBookingCreated, outboxPayload(t, booking.ID), now)))

	require.NoError(t, booking.Pay(now.Add(time.Minute)))
	ticket := &domainModel.Ticket{ID: domainModel.NewTicketID(), SeatID: seats[0].ID, Status: domainModel.TicketStatusValid}
	payMsg := ports.NewInboxMessage(ports.ConsumerConfirmPayment, uuid.New())
	require.NoError(t, testBookings.SavePaymentResultWithOutbox(ctx, payMsg, booking, []*domainModel.Ticket{ticket}, ports.NewOutboxAt(ports.OutboxBookingPayConfirmed, outboxPayload(t, booking.ID), now.Add(time.Minute))))

	// Подтверждаем возврат.
	refundMsg := ports.NewInboxMessage(ports.ConsumerConfirmRefund, uuid.New())
	require.NoError(t, booking.ConfirmRefund())
	refundOutbox := ports.NewOutboxAt(ports.OutboxBookingRefundConfirmed, outboxPayload(t, booking.ID), now.Add(2*time.Minute))
	require.NoError(t, testBookings.ConfirmRefundWithOutbox(ctx, refundMsg, booking, nil, refundOutbox))

	// Повтор того же сообщения — уже обработано.
	err := testBookings.ConfirmRefundWithOutbox(ctx, refundMsg, booking, nil, refundOutbox)
	require.ErrorIs(t, err, ports.ErrAlreadyProcessed)

	got, err := testBookings.GetByID(ctx, booking.ID)
	require.NoError(t, err)
	require.Equal(t, domainModel.BookingStatusRefunded, got.Status)

	tickets, err := testBookings.GetTicketsByBookingID(ctx, booking.ID)
	require.NoError(t, err)
	require.Len(t, tickets, 1)
	require.Equal(t, domainModel.TicketStatusRefunded, tickets[0].Status)

	var seatStatus string
	require.NoError(t, testPool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, uuid.UUID(seats[0].ID).String()).Scan(&seatStatus))
	require.Equal(t, "free", seatStatus)
}

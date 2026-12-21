package bookingrepo

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	pgbase "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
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
	t.Cleanup(func() { mock.Close() })
	return mock
}

func newBooking(now time.Time) (*domainModel.Booking, domainModel.Seat) {
	seatID := domainModel.NewSeatID()
	eventID := domainModel.NewEventID()
	userID := domainModel.NewUserID()
	seat := domainModel.Seat{ID: seatID, EventID: eventID, Row: "A", Number: "1", Price: 1000, Status: domainModel.SeatStatusFree}
	booking, _ := domainModel.NewBooking(userID, eventID, []domainModel.Seat{seat}, now)
	return booking, seat
}

func TestRepository_UsesProvidedTracerProvider(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	mock := newMockPool(t)
	repo := New(mock, tp)
	id := domainModel.NewBookingID()

	mock.ExpectQuery(`SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at`).
		WithArgs(pgbase.ToPGUUID(uuid.UUID(id))).
		WillReturnError(pgx.ErrNoRows)

	_, err := repo.GetByID(context.Background(), id)
	require.ErrorIs(t, err, domainModel.ErrNotFound)
	require.NoError(t, mock.ExpectationsWereMet())

	spans := exporter.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, "postgres.BookingRepository.GetByID", spans[0].Name)
}

func TestRepository_CreateWithOutbox(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	booking, seat := newBooking(now)
	outbox := ports.NewOutboxAt(ports.OutboxBookingCreated, []byte(`{"ok":true}`), now)

	t.Run("success", func(t *testing.T) {
		exporter := setupTestTracer(t)
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id, event_id, status`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(seat.ID))}).
			WillReturnRows(pgxmock.NewRows([]string{"id", "event_id", "status"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(seat.ID)), pgbase.ToPGUUID(uuid.UUID(seat.EventID)), "free"))
		mock.ExpectExec(`INSERT INTO orders`).
			WithArgs(
				pgbase.ToPGUUID(uuid.UUID(booking.ID)),
				pgbase.ToPGUUID(uuid.UUID(booking.UserID)),
				pgbase.ToPGUUID(uuid.UUID(booking.EventID)),
				string(booking.Status),
				int32(booking.TotalPrice),
				booking.ExpiresAt,
				booking.PromoCode,
				booking.DiscountPercent,
				booking.CreatedAt,
			).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`INSERT INTO order_items`).
			WithArgs(pgxmock.AnyArg(), pgxmock.AnyArg()).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`UPDATE event_seats`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(seat.ID))}, booking.ExpiresAt).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectExec(`INSERT INTO outbox`).
			WithArgs(
				pgbase.ToPGUUID(uuid.UUID(outbox.ID)),
				string(outbox.EventType),
				outbox.Payload,
				outbox.CreatedAt,
			).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectCommit()

		err := repo.CreateWithOutbox(context.Background(), booking, outbox)
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())

		spans := exporter.GetSpans()
		require.Len(t, spans, 1)
		require.Equal(t, "postgres.BookingRepository.CreateWithOutbox", spans[0].Name)
	})

	t.Run("seat already booked returns error and rolls back", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT id, event_id, status`).
			WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(seat.ID))}).
			WillReturnRows(pgxmock.NewRows([]string{"id", "event_id", "status"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(seat.ID)), pgbase.ToPGUUID(uuid.UUID(seat.EventID)), "booked"))
		mock.ExpectRollback()

		err := repo.CreateWithOutbox(context.Background(), booking, outbox)
		require.Error(t, err)
		require.ErrorIs(t, err, domainModel.ErrBookingCannotBeCreated)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestRepository_GetByID_LoadsSeats(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	booking, seat := newBooking(now)

	mock := newMockPool(t)
	repo := New(mock)

	mock.ExpectQuery(`SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at`).
		WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
		WillReturnRows(pgxmock.NewRows([]string{"id", "buyer_id", "event_id", "status", "total", "hold_expires_at", "promo_code", "discount_percent", "created_at"}).
			AddRow(
				pgbase.ToPGUUID(uuid.UUID(booking.ID)),
				pgbase.ToPGUUID(uuid.UUID(booking.UserID)),
				pgbase.ToPGUUID(uuid.UUID(booking.EventID)),
				string(booking.Status),
				int64(booking.TotalPrice),
				booking.ExpiresAt,
				booking.PromoCode,
				int32(booking.DiscountPercent),
				booking.CreatedAt,
			))
	mock.ExpectQuery(`SELECT oi.order_id, es.id, es.event_id, es.row_label, es.seat_number, es.price, es.status, es.expires_at`).
		WithArgs([]pgtype.UUID{pgbase.ToPGUUID(uuid.UUID(booking.ID))}).
		WillReturnRows(pgxmock.NewRows([]string{"order_id", "id", "event_id", "row_label", "seat_number", "price", "status", "expires_at"}).
			AddRow(
				pgbase.ToPGUUID(uuid.UUID(booking.ID)),
				pgbase.ToPGUUID(uuid.UUID(seat.ID)),
				pgbase.ToPGUUID(uuid.UUID(seat.EventID)),
				"A", int32(1), int32(1000), "booked", pgtype.Timestamptz{Time: booking.ExpiresAt, Valid: true},
			))

	got, err := repo.GetByID(context.Background(), booking.ID)
	require.NoError(t, err)
	require.Equal(t, booking.ID, got.ID)
	require.Len(t, got.Seats, 1)
	require.Equal(t, seat.ID, got.Seats[0].ID)
	require.Equal(t, "1", got.Seats[0].Number)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRepository_SavePaymentResultWithOutbox(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	booking, seat := newBooking(now)
	msg := ports.NewInboxMessage(ports.ConsumerConfirmPayment, uuid.New())
	outbox := ports.NewOutboxAt(ports.OutboxBookingPayConfirmed, []byte(`{"paid":true}`), now)
	ticket := &domainModel.Ticket{ID: domainModel.NewTicketID(), SeatID: seat.ID, Status: domainModel.TicketStatusValid}
	booking.Status = domainModel.BookingStatusPaid

	t.Run("success creates tickets and marks occupy", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO inbox`).
			WithArgs(msg.Consumer, pgbase.ToPGUUID(msg.MessageID)).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectQuery(`SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
			WillReturnRows(pgxmock.NewRows([]string{"id", "buyer_id", "event_id", "status", "total", "hold_expires_at", "promo_code", "discount_percent", "created_at"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(booking.ID)), pgbase.ToPGUUID(uuid.UUID(booking.UserID)), pgbase.ToPGUUID(uuid.UUID(booking.EventID)), "pending", int64(1000), booking.ExpiresAt, "", int32(0), booking.CreatedAt))
		mock.ExpectExec(`UPDATE orders`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID)), "paid", int32(1000), booking.ExpiresAt, "", 0).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectExec(`UPDATE event_seats`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		// select order_items for tickets
		orderItemID := pgbase.ToPGUUID(uuid.New())
		mock.ExpectQuery(`SELECT id, seat_id FROM order_items WHERE order_id = \$1`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
			WillReturnRows(pgxmock.NewRows([]string{"id", "seat_id"}).
				AddRow(orderItemID, pgbase.ToPGUUID(uuid.UUID(seat.ID))))
		mock.ExpectExec(`INSERT INTO tickets`).
			WithArgs(pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg()).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`INSERT INTO outbox`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(outbox.ID)), string(outbox.EventType), outbox.Payload, outbox.CreatedAt).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectCommit()

		err := repo.SavePaymentResultWithOutbox(context.Background(), msg, booking, []*domainModel.Ticket{ticket}, outbox)
		require.NoError(t, err)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("duplicate inbox returns ErrAlreadyProcessed", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO inbox`).
			WithArgs(msg.Consumer, pgbase.ToPGUUID(msg.MessageID)).
			WillReturnResult(pgxmock.NewResult("INSERT", 0))
		mock.ExpectRollback()

		err := repo.SavePaymentResultWithOutbox(context.Background(), msg, booking, []*domainModel.Ticket{ticket}, outbox)
		require.ErrorIs(t, err, ports.ErrAlreadyProcessed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("already paid returns ErrBookingAlreadyPaid", func(t *testing.T) {
		mock := newMockPool(t)
		repo := New(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`INSERT INTO inbox`).
			WithArgs(msg.Consumer, pgbase.ToPGUUID(msg.MessageID)).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectQuery(`SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at`).
			WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
			WillReturnRows(pgxmock.NewRows([]string{"id", "buyer_id", "event_id", "status", "total", "hold_expires_at", "promo_code", "discount_percent", "created_at"}).
				AddRow(pgbase.ToPGUUID(uuid.UUID(booking.ID)), pgbase.ToPGUUID(uuid.UUID(booking.UserID)), pgbase.ToPGUUID(uuid.UUID(booking.EventID)), "paid", int64(1000), booking.ExpiresAt, "", int32(0), booking.CreatedAt))
		mock.ExpectRollback()

		err := repo.SavePaymentResultWithOutbox(context.Background(), msg, booking, []*domainModel.Ticket{ticket}, outbox)
		require.ErrorIs(t, err, domainModel.ErrBookingAlreadyPaid)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestRepository_ConfirmRefundWithOutbox_Idempotent(t *testing.T) {
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	booking, _ := newBooking(now)
	booking.Status = domainModel.BookingStatusRefunded
	msg := ports.NewInboxMessage(ports.ConsumerConfirmRefund, uuid.New())
	outbox := ports.NewOutboxAt(ports.OutboxBookingRefundConfirmed, []byte(`{"refunded":true}`), now)

	mock := newMockPool(t)
	repo := New(mock)

	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO inbox`).
		WithArgs(msg.Consumer, pgbase.ToPGUUID(msg.MessageID)).
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectQuery(`SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at`).
		WithArgs(pgbase.ToPGUUID(uuid.UUID(booking.ID))).
		WillReturnRows(pgxmock.NewRows([]string{"id", "buyer_id", "event_id", "status", "total", "hold_expires_at", "promo_code", "discount_percent", "created_at"}).
			AddRow(pgbase.ToPGUUID(uuid.UUID(booking.ID)), pgbase.ToPGUUID(uuid.UUID(booking.UserID)), pgbase.ToPGUUID(uuid.UUID(booking.EventID)), "refunded", int64(1000), booking.ExpiresAt, "", int32(0), booking.CreatedAt))
	mock.ExpectRollback()

	err := repo.ConfirmRefundWithOutbox(context.Background(), msg, booking, nil, outbox)
	require.ErrorIs(t, err, domainModel.ErrBookingRefundAlreadyConfirmed)
	require.NoError(t, mock.ExpectationsWereMet())
}

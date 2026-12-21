package bookingrepo

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	pg "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// BookingRepository реализует ports.BookingRepository поверх PostgreSQL.
type Repository struct {
	db     pg.DB
	tracer trace.Tracer
}

// NewBookingRepository создаёт PostgreSQL-репозиторий бронирований.
// Необязательный provider позволяет направить спаны репозитория в тот же
// TracerProvider, что передан в NewPool; без него используется глобальный.
func New(db pg.DB, provider ...trace.TracerProvider) *Repository {
	var tp trace.TracerProvider
	if len(provider) > 0 {
		tp = provider[0]
	}
	return &Repository{db: db, tracer: pg.NewTracer(tp)}
}

var _ ports.BookingRepository = (*Repository)(nil)

func (r *Repository) CreateWithOutbox(ctx context.Context, booking *domainModel.Booking, event *ports.Outbox) (err error) {
	if booking == nil {
		return fmt.Errorf("%w: бронь не передана", domainModel.ErrInvalidValue)
	}
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.CreateWithOutbox",
		attribute.String("booking.id", uuid.UUID(booking.ID).String()),
		attribute.String("user.id", uuid.UUID(booking.UserID).String()),
		attribute.String("event.id", uuid.UUID(booking.EventID).String()),
		attribute.Int("booking.seats_count", len(booking.Seats)),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции создания брони: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	if err = lockAndValidateSeatsForBooking(ctx, tx, booking); err != nil {
		return err
	}

	total, err := pg.MoneyToInt32(booking.TotalPrice)
	if err != nil {
		return err
	}
	const insertOrder = `
		INSERT INTO orders (id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	if _, err = tx.Exec(ctx, insertOrder,
		pg.ToPGUUID(uuid.UUID(booking.ID)),
		pg.ToPGUUID(uuid.UUID(booking.UserID)),
		pg.ToPGUUID(uuid.UUID(booking.EventID)),
		string(booking.Status),
		total,
		booking.ExpiresAt,
		booking.PromoCode,
		booking.DiscountPercent,
		booking.CreatedAt,
	); err != nil {
		return fmt.Errorf("вставка брони %s: %w", uuid.UUID(booking.ID), err)
	}

	if err = insertOrderItems(ctx, tx, booking); err != nil {
		return err
	}
	if err = markSeatsBooked(ctx, tx, booking); err != nil {
		return err
	}
	if err = pg.InsertOutbox(ctx, tx, event); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит создания брони %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, id domainModel.BookingID) (_ *domainModel.Booking, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.GetByID",
		attribute.String("booking.id", uuid.UUID(id).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `
		SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at
		FROM orders
		WHERE id = $1
	`
	booking, err := scanBooking(r.db.QueryRow(ctx, query, pg.ToPGUUID(uuid.UUID(id))))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domainModel.ErrNotFound
		}
		return nil, fmt.Errorf("получение брони %s: %w", uuid.UUID(id), err)
	}
	seats, err := r.loadSeatsForBookings(ctx, r.db, []domainModel.BookingID{booking.ID})
	if err != nil {
		return nil, err
	}
	booking.Seats = seats[booking.ID]
	return booking, nil
}

func (r *Repository) GetByUser(ctx context.Context, userID domainModel.UserID) (_ []*domainModel.Booking, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.GetByUser",
		attribute.String("user.id", uuid.UUID(userID).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `
		SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at
		FROM orders
		WHERE buyer_id = $1
		ORDER BY created_at DESC, id ASC
	`
	return r.queryBookingsWithSeats(ctx, query, pg.ToPGUUID(uuid.UUID(userID)))
}

func (r *Repository) CountActiveByUser(ctx context.Context, userID domainModel.UserID) (_ int, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.CountActiveByUser",
		attribute.String("user.id", uuid.UUID(userID).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `SELECT COUNT(*) FROM orders WHERE buyer_id = $1 AND status = 'pending'`
	var count int
	if err = r.db.QueryRow(ctx, query, pg.ToPGUUID(uuid.UUID(userID))).Scan(&count); err != nil {
		return 0, fmt.Errorf("подсчёт активных броней пользователя %s: %w", uuid.UUID(userID), err)
	}
	return count, nil
}

func (r *Repository) UpdateWithOutbox(ctx context.Context, booking *domainModel.Booking, event *ports.Outbox) (err error) {
	if booking == nil {
		return fmt.Errorf("%w: бронь не передана", domainModel.ErrInvalidValue)
	}
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.UpdateWithOutbox",
		attribute.String("booking.id", uuid.UUID(booking.ID).String()),
		attribute.String("booking.status", string(booking.Status)),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции обновления брони: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	locked, err := lockOrder(ctx, tx, booking.ID)
	if err != nil {
		return err
	}
	if locked.Status != booking.Status {
		return domainModel.ErrBookingNotPayable
	}

	total, err := pg.MoneyToInt32(booking.TotalPrice)
	if err != nil {
		return err
	}
	const query = `
		UPDATE orders
		SET status = $2, total = $3, hold_expires_at = $4, promo_code = $5, discount_percent = $6
		WHERE id = $1
	`
	tag, err := tx.Exec(ctx, query,
		pg.ToPGUUID(uuid.UUID(booking.ID)),
		string(booking.Status),
		total,
		booking.ExpiresAt,
		booking.PromoCode,
		booking.DiscountPercent,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "invoiced_order_total" {
			return domainModel.ErrBookingNotPayable
		}
		return fmt.Errorf("обновление брони %s: %w", uuid.UUID(booking.ID), err)
	}
	if tag.RowsAffected() == 0 {
		return domainModel.ErrNotFound
	}
	if err = pg.InsertOutbox(ctx, tx, event); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит обновления брони %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func (r *Repository) CancelWithOutbox(ctx context.Context, booking *domainModel.Booking, event *ports.Outbox) (err error) {
	if booking == nil {
		return fmt.Errorf("%w: бронь не передана", domainModel.ErrInvalidValue)
	}
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.CancelWithOutbox",
		attribute.String("booking.id", uuid.UUID(booking.ID).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции отмены брони: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	if _, err = lockOrder(ctx, tx, booking.ID); err != nil {
		return err
	}

	const updateOrder = `UPDATE orders SET status = $2 WHERE id = $1`
	tag, err := tx.Exec(ctx, updateOrder, pg.ToPGUUID(uuid.UUID(booking.ID)), string(booking.Status))
	if err != nil {
		return fmt.Errorf("обновление статуса брони %s: %w", uuid.UUID(booking.ID), err)
	}
	if tag.RowsAffected() == 0 {
		return domainModel.ErrNotFound
	}

	// Освобождаем только места этой брони и только те, что ещё в холде.
	const releaseSeats = `
		UPDATE event_seats
		SET status = 'free', expires_at = NULL
		WHERE id IN (SELECT seat_id FROM order_items WHERE order_id = $1)
		  AND status = 'booked'
	`
	if _, err = tx.Exec(ctx, releaseSeats, pg.ToPGUUID(uuid.UUID(booking.ID))); err != nil {
		return fmt.Errorf("освобождение мест брони %s: %w", uuid.UUID(booking.ID), err)
	}

	if err = pg.InsertOutbox(ctx, tx, event); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит отмены брони %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func (r *Repository) SavePaymentResultWithOutbox(
	ctx context.Context,
	msg ports.InboxMessage,
	booking *domainModel.Booking,
	tickets []*domainModel.Ticket,
	event *ports.Outbox,
) (err error) {
	if booking == nil {
		return fmt.Errorf("%w: бронь не передана", domainModel.ErrInvalidValue)
	}
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.SavePaymentResultWithOutbox",
		attribute.String("booking.id", uuid.UUID(booking.ID).String()),
		attribute.String("booking.status", string(booking.Status)),
		attribute.String("inbox.consumer", msg.Consumer),
		attribute.String("inbox.message_id", msg.MessageID.String()),
		attribute.Int("tickets.count", len(tickets)),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции сохранения результата оплаты: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	if err = insertInboxOrAlreadyProcessed(ctx, tx, msg); err != nil {
		return err
	}

	locked, err := lockOrder(ctx, tx, booking.ID)
	if err != nil {
		return err
	}
	if locked.Status == domainModel.BookingStatusPaid {
		return domainModel.ErrBookingAlreadyPaid
	}

	total, err := pg.MoneyToInt32(booking.TotalPrice)
	if err != nil {
		return err
	}
	const updateOrder = `
		UPDATE orders
		SET status = $2, total = $3, hold_expires_at = $4, promo_code = $5, discount_percent = $6
		WHERE id = $1
	`
	if _, err = tx.Exec(ctx, updateOrder,
		pg.ToPGUUID(uuid.UUID(booking.ID)),
		string(booking.Status),
		total,
		booking.ExpiresAt,
		booking.PromoCode,
		booking.DiscountPercent,
	); err != nil {
		return fmt.Errorf("обновление брони %s при подтверждении оплаты: %w", uuid.UUID(booking.ID), err)
	}

	switch booking.Status {
	case domainModel.BookingStatusPaid:
		if err = occupySeatsByOrder(ctx, tx, booking.ID); err != nil {
			return err
		}
		if err = insertTicketsForBooking(ctx, tx, booking.ID, tickets); err != nil {
			return err
		}
	case domainModel.BookingStatusFailed:
		// Билеты не создаём; места/холд остаются как есть (холд мог истечь).
	default:
		return fmt.Errorf("%w: неподдерживаемый статус брони %s для сохранения результата оплаты", domainModel.ErrInvalidValue, booking.Status)
	}

	if err = pg.InsertOutbox(ctx, tx, event); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит сохранения результата оплаты %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func (r *Repository) GetTicketsByBookingID(ctx context.Context, bookingID domainModel.BookingID) (_ []*domainModel.Ticket, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.GetTicketsByBookingID",
		attribute.String("booking.id", uuid.UUID(bookingID).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `
		SELECT t.id, oi.seat_id, t.status
		FROM tickets t
		JOIN order_items oi ON oi.id = t.order_item_id
		WHERE oi.order_id = $1
		ORDER BY t.id
	`
	rows, err := r.db.Query(ctx, query, pg.ToPGUUID(uuid.UUID(bookingID)))
	if err != nil {
		return nil, fmt.Errorf("выборка билетов брони %s: %w", uuid.UUID(bookingID), err)
	}
	defer rows.Close()

	tickets := make([]*domainModel.Ticket, 0)
	for rows.Next() {
		var (
			rawID     pgtype.UUID
			rawSeatID pgtype.UUID
			status    string
		)
		if err = rows.Scan(&rawID, &rawSeatID, &status); err != nil {
			return nil, fmt.Errorf("чтение билета брони %s: %w", uuid.UUID(bookingID), err)
		}
		tickets = append(tickets, &domainModel.Ticket{
			ID:     domainModel.TicketID(pg.FromPGUUID(rawID)),
			SeatID: domainModel.SeatID(pg.FromPGUUID(rawSeatID)),
			Status: domainModel.TicketStatus(status),
		})
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("итерация по билетам брони %s: %w", uuid.UUID(bookingID), err)
	}
	return tickets, nil
}

func (r *Repository) ConfirmRefundWithOutbox(
	ctx context.Context,
	msg ports.InboxMessage,
	booking *domainModel.Booking,
	_ []*domainModel.Ticket,
	event *ports.Outbox,
) (err error) {
	if booking == nil {
		return fmt.Errorf("%w: бронь не передана", domainModel.ErrInvalidValue)
	}
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.ConfirmRefundWithOutbox",
		attribute.String("booking.id", uuid.UUID(booking.ID).String()),
		attribute.String("inbox.consumer", msg.Consumer),
		attribute.String("inbox.message_id", msg.MessageID.String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции подтверждения возврата: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	if err = insertInboxOrAlreadyProcessed(ctx, tx, msg); err != nil {
		return err
	}

	locked, err := lockOrder(ctx, tx, booking.ID)
	if err != nil {
		return err
	}
	if locked.Status == domainModel.BookingStatusRefunded {
		return domainModel.ErrBookingRefundAlreadyConfirmed
	}

	// Блокируем билеты брони и проверяем, что возврат допустим.
	const lockTickets = `
		SELECT t.id, t.status
		FROM tickets t
		JOIN order_items oi ON oi.id = t.order_item_id
		WHERE oi.order_id = $1
		FOR UPDATE OF t
	`
	rows, err := tx.Query(ctx, lockTickets, pg.ToPGUUID(uuid.UUID(booking.ID)))
	if err != nil {
		return fmt.Errorf("блокировка билетов брони %s: %w", uuid.UUID(booking.ID), err)
	}
	for rows.Next() {
		var (
			rawID  pgtype.UUID
			status string
		)
		if err = rows.Scan(&rawID, &status); err != nil {
			rows.Close()
			return fmt.Errorf("чтение билета при возврате %s: %w", uuid.UUID(booking.ID), err)
		}
		st := domainModel.TicketStatus(status)
		if st == domainModel.TicketStatusUsed || st == domainModel.TicketStatusRefunded {
			rows.Close()
			return fmt.Errorf("%w: билет %s в статусе %s", domainModel.ErrTicketCannotBeRefund, pg.FromPGUUID(rawID), st)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("итерация по билетам при возврате %s: %w", uuid.UUID(booking.ID), err)
	}
	rows.Close()

	const updateOrder = `
		UPDATE orders
		SET status = $2, total = $3, hold_expires_at = $4, promo_code = $5, discount_percent = $6
		WHERE id = $1
	`
	if _, err = tx.Exec(ctx, updateOrder,
		pg.ToPGUUID(uuid.UUID(booking.ID)),
		string(booking.Status),
		booking.TotalPrice,
		booking.ExpiresAt,
		booking.PromoCode,
		booking.DiscountPercent,
	); err != nil {
		return fmt.Errorf("обновление брони %s при возврате: %w", uuid.UUID(booking.ID), err)
	}

	const refundTickets = `
		UPDATE tickets
		SET status = 'refunded'
		WHERE order_item_id IN (SELECT id FROM order_items WHERE order_id = $1)
		  AND status = 'valid'
	`
	if _, err = tx.Exec(ctx, refundTickets, pg.ToPGUUID(uuid.UUID(booking.ID))); err != nil {
		return fmt.Errorf("обновление билетов при возврате брони %s: %w", uuid.UUID(booking.ID), err)
	}

	// Освобождаем места этой брони (occupy/booked -> free).
	const releaseSeats = `
		UPDATE event_seats
		SET status = 'free', expires_at = NULL
		WHERE id IN (SELECT seat_id FROM order_items WHERE order_id = $1)
		  AND status IN ('booked', 'occupy')
	`
	if _, err = tx.Exec(ctx, releaseSeats, pg.ToPGUUID(uuid.UUID(booking.ID))); err != nil {
		return fmt.Errorf("освобождение мест при возврате брони %s: %w", uuid.UUID(booking.ID), err)
	}

	if err = pg.InsertOutbox(ctx, tx, event); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит подтверждения возврата %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func (r *Repository) GetExpiredPendingBookings(ctx context.Context, now time.Time, limit int) (_ []*domainModel.Booking, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.GetExpiredPendingBookings",
		attribute.Int("limit", limit),
		attribute.String("now", now.UTC().Format(time.RFC3339Nano)),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `
		SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at
		FROM orders
		WHERE status = 'pending' AND hold_expires_at <= $1
		ORDER BY hold_expires_at ASC, id ASC
		LIMIT $2
	`
	return r.queryBookingsWithSeats(ctx, query, now, limit)
}

func (r *Repository) Release(ctx context.Context, id domainModel.BookingID) (err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.Release",
		attribute.String("booking.id", uuid.UUID(id).String()),
	)
	defer func() { pg.FinishSpan(span, err) }()

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начало транзакции снятия брони: %w", err)
	}
	defer pg.TxRollback(ctx, tx)

	locked, err := lockOrder(ctx, tx, id)
	if err != nil {
		return err
	}

	if locked.Status == domainModel.BookingStatusPending {
		const updateOrder = `UPDATE orders SET status = 'failed' WHERE id = $1 AND status = 'pending'`
		if _, err = tx.Exec(ctx, updateOrder, pg.ToPGUUID(uuid.UUID(id))); err != nil {
			return fmt.Errorf("перевод просроченной брони %s в failed: %w", uuid.UUID(id), err)
		}
		const releaseSeats = `
			UPDATE event_seats
			SET status = 'free', expires_at = NULL
			WHERE id IN (SELECT seat_id FROM order_items WHERE order_id = $1)
			  AND status = 'booked'
		`
		if _, err = tx.Exec(ctx, releaseSeats, pg.ToPGUUID(uuid.UUID(id))); err != nil {
			return fmt.Errorf("освобождение мест просроченной брони %s: %w", uuid.UUID(id), err)
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("коммит снятия брони %s: %w", uuid.UUID(id), err)
	}
	return nil
}

func (r *Repository) GetByEventAndStatus(ctx context.Context, eventID domainModel.EventID, status domainModel.BookingStatus) (_ []*domainModel.Booking, err error) {
	ctx, span := pg.StartSpan(ctx, r.tracer, "postgres.BookingRepository.GetByEventAndStatus",
		attribute.String("event.id", uuid.UUID(eventID).String()),
		attribute.String("booking.status", string(status)),
	)
	defer func() { pg.FinishSpan(span, err) }()

	const query = `
		SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at
		FROM orders
		WHERE event_id = $1 AND status = $2
		ORDER BY created_at ASC, id ASC
	`
	return r.queryBookingsWithSeats(ctx, query, pg.ToPGUUID(uuid.UUID(eventID)), string(status))
}

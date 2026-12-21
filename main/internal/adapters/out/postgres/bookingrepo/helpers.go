package bookingrepo

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	pg "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type rowScanner interface {
	Scan(dest ...any) error
}

type queryRower interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func scanBooking(scanner rowScanner) (*domainModel.Booking, error) {
	var (
		rawID      pgtype.UUID
		rawUserID  pgtype.UUID
		rawEventID pgtype.UUID
		status     string
		total      int64
		expiresAt  time.Time
		promoCode  string
		discount   int32
		createdAt  time.Time
	)
	if err := scanner.Scan(&rawID, &rawUserID, &rawEventID, &status, &total, &expiresAt, &promoCode, &discount, &createdAt); err != nil {
		return nil, err
	}
	return &domainModel.Booking{
		ID:              domainModel.BookingID(pg.FromPGUUID(rawID)),
		UserID:          domainModel.UserID(pg.FromPGUUID(rawUserID)),
		EventID:         domainModel.EventID(pg.FromPGUUID(rawEventID)),
		Status:          domainModel.BookingStatus(status),
		TotalPrice:      domainModel.Money(total),
		ExpiresAt:       expiresAt,
		PromoCode:       promoCode,
		DiscountPercent: int(discount),
		CreatedAt:       createdAt,
	}, nil
}

func (r *Repository) queryBookingsWithSeats(ctx context.Context, query string, args ...any) ([]*domainModel.Booking, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("выборка броней: %w", err)
	}
	defer rows.Close()

	bookings := make([]*domainModel.Booking, 0)
	ids := make([]domainModel.BookingID, 0)
	for rows.Next() {
		b, scanErr := scanBooking(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("чтение строки брони: %w", scanErr)
		}
		bookings = append(bookings, b)
		ids = append(ids, b.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("итерация по броням: %w", err)
	}
	if len(bookings) == 0 {
		return bookings, nil
	}
	seatsByBooking, err := r.loadSeatsForBookings(ctx, r.db, ids)
	if err != nil {
		return nil, err
	}
	for _, b := range bookings {
		b.Seats = seatsByBooking[b.ID]
	}
	return bookings, nil
}

func (r *Repository) loadSeatsForBookings(ctx context.Context, q queryRower, bookingIDs []domainModel.BookingID) (map[domainModel.BookingID][]domainModel.Seat, error) {
	result := make(map[domainModel.BookingID][]domainModel.Seat, len(bookingIDs))
	if len(bookingIDs) == 0 {
		return result, nil
	}
	pgIDs := make([]pgtype.UUID, len(bookingIDs))
	for i, id := range bookingIDs {
		pgIDs[i] = pg.ToPGUUID(uuid.UUID(id))
	}
	const query = `
		SELECT oi.order_id, es.id, es.event_id, es.row_label, es.seat_number, es.price, es.status, es.expires_at
		FROM order_items oi
		JOIN event_seats es ON es.id = oi.seat_id
		WHERE oi.order_id = ANY($1)
		ORDER BY oi.order_id, length(es.row_label), es.row_label, es.seat_number
	`
	rows, err := q.Query(ctx, query, pgIDs)
	if err != nil {
		return nil, fmt.Errorf("выборка мест броней: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			rawOrderID pgtype.UUID
			rawID      pgtype.UUID
			rawEventID pgtype.UUID
			rowLabel   string
			seatNumber int32
			price      int32
			status     string
			expiresAt  pgtype.Timestamptz
		)
		if err = rows.Scan(&rawOrderID, &rawID, &rawEventID, &rowLabel, &seatNumber, &price, &status, &expiresAt); err != nil {
			return nil, fmt.Errorf("чтение места брони: %w", err)
		}
		bookingID := domainModel.BookingID(pg.FromPGUUID(rawOrderID))
		result[bookingID] = append(result[bookingID], domainModel.Seat{
			ID:          domainModel.SeatID(pg.FromPGUUID(rawID)),
			EventID:     domainModel.EventID(pg.FromPGUUID(rawEventID)),
			Row:         rowLabel,
			Number:      fmt.Sprintf("%d", seatNumber),
			Price:       domainModel.Money(price),
			Status:      domainModel.SeatStatus(status),
			BookedUntil: pg.FromPGTimestamptz(expiresAt),
		})
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("итерация по местам броней: %w", err)
	}
	return result, nil
}

func lockAndValidateSeatsForBooking(ctx context.Context, tx pgx.Tx, booking *domainModel.Booking) error {
	if len(booking.Seats) == 0 {
		return fmt.Errorf("%w: в брони нет мест", domainModel.ErrBookingCannotBeCreated)
	}
	seatIDs := make([]pgtype.UUID, 0, len(booking.Seats))
	seen := make(map[domainModel.SeatID]struct{}, len(booking.Seats))
	for _, s := range booking.Seats {
		if _, ok := seen[s.ID]; ok {
			return fmt.Errorf("%w: места повторяются", domainModel.ErrBookingCannotBeCreated)
		}
		seen[s.ID] = struct{}{}
		seatIDs = append(seatIDs, pg.ToPGUUID(uuid.UUID(s.ID)))
	}

	const query = `
		SELECT id, event_id, status
		FROM event_seats
		WHERE id = ANY($1)
		ORDER BY id
		FOR UPDATE
	`
	rows, err := tx.Query(ctx, query, seatIDs)
	if err != nil {
		return fmt.Errorf("блокировка мест для брони %s: %w", uuid.UUID(booking.ID), err)
	}
	defer rows.Close()

	found := 0
	for rows.Next() {
		var (
			rawID      pgtype.UUID
			rawEventID pgtype.UUID
			status     string
		)
		if err = rows.Scan(&rawID, &rawEventID, &status); err != nil {
			return fmt.Errorf("чтение заблокированного места: %w", err)
		}
		found++
		seatEventID := domainModel.EventID(pg.FromPGUUID(rawEventID))
		if seatEventID != booking.EventID {
			return fmt.Errorf("%w: место не относится к мероприятию", domainModel.ErrBookingCannotBeCreated)
		}
		if domainModel.SeatStatus(status) != domainModel.SeatStatusFree {
			return fmt.Errorf("%w: место уже занято", domainModel.ErrBookingCannotBeCreated)
		}
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("итерация по заблокированным местам: %w", err)
	}
	if found != len(seatIDs) {
		return domainModel.ErrNotFound
	}
	return nil
}

func insertOrderItems(ctx context.Context, tx pgx.Tx, booking *domainModel.Booking) error {
	n := len(booking.Seats)
	orderIDs := make([]pgtype.UUID, n)
	seatIDs := make([]pgtype.UUID, n)
	orderID := pg.ToPGUUID(uuid.UUID(booking.ID))
	for i, s := range booking.Seats {
		orderIDs[i] = orderID
		seatIDs[i] = pg.ToPGUUID(uuid.UUID(s.ID))
	}
	const query = `
		INSERT INTO order_items (order_id, seat_id)
		SELECT * FROM unnest($1::uuid[], $2::uuid[])
	`
	if _, err := tx.Exec(ctx, query, orderIDs, seatIDs); err != nil {
		return fmt.Errorf("вставка позиций брони %s: %w", uuid.UUID(booking.ID), err)
	}
	return nil
}

func markSeatsBooked(ctx context.Context, tx pgx.Tx, booking *domainModel.Booking) error {
	seatIDs := make([]pgtype.UUID, len(booking.Seats))
	for i, s := range booking.Seats {
		seatIDs[i] = pg.ToPGUUID(uuid.UUID(s.ID))
	}
	const query = `
		UPDATE event_seats
		SET status = 'booked', expires_at = $2
		WHERE id = ANY($1) AND status = 'free'
	`
	tag, err := tx.Exec(ctx, query, seatIDs, booking.ExpiresAt)
	if err != nil {
		return fmt.Errorf("пометка мест забронированными для брони %s: %w", uuid.UUID(booking.ID), err)
	}
	if tag.RowsAffected() != int64(len(seatIDs)) {
		return fmt.Errorf("%w: не все места удалось забронировать", domainModel.ErrBookingCannotBeCreated)
	}
	return nil
}

func insertInboxOrAlreadyProcessed(ctx context.Context, tx pgx.Tx, msg ports.InboxMessage) error {
	if !msg.IsValid() {
		return ports.ErrInvalidInboxMessage
	}
	const query = `
		INSERT INTO inbox (consumer, message_id)
		VALUES ($1, $2)
		ON CONFLICT (consumer, message_id) DO NOTHING
	`
	tag, err := tx.Exec(ctx, query, msg.Consumer, pg.ToPGUUID(msg.MessageID))
	if err != nil {
		return fmt.Errorf("фиксация inbox-сообщения %s/%s: %w", msg.Consumer, msg.MessageID, err)
	}
	if tag.RowsAffected() == 0 {
		return ports.ErrAlreadyProcessed
	}
	return nil
}

func lockOrder(ctx context.Context, tx pgx.Tx, bookingID domainModel.BookingID) (*domainModel.Booking, error) {
	const query = `
		SELECT id, buyer_id, event_id, status, total, hold_expires_at, promo_code, discount_percent, created_at
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`
	b, err := scanBooking(tx.QueryRow(ctx, query, pg.ToPGUUID(uuid.UUID(bookingID))))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domainModel.ErrNotFound
		}
		return nil, fmt.Errorf("блокировка брони %s: %w", uuid.UUID(bookingID), err)
	}
	return b, nil
}

func occupySeatsByOrder(ctx context.Context, tx pgx.Tx, bookingID domainModel.BookingID) error {
	const query = `
		UPDATE event_seats
		SET status = 'occupy', expires_at = NULL
		WHERE id IN (SELECT seat_id FROM order_items WHERE order_id = $1)
	`
	if _, err := tx.Exec(ctx, query, pg.ToPGUUID(uuid.UUID(bookingID))); err != nil {
		return fmt.Errorf("перевод мест брони %s в occupy: %w", uuid.UUID(bookingID), err)
	}
	return nil
}

func insertTicketsForBooking(ctx context.Context, tx pgx.Tx, bookingID domainModel.BookingID, tickets []*domainModel.Ticket) error {
	if len(tickets) == 0 {
		return nil
	}
	// Получаем order_item_id для каждого seat_id этой брони.
	const itemsQuery = `SELECT id, seat_id FROM order_items WHERE order_id = $1`
	rows, err := tx.Query(ctx, itemsQuery, pg.ToPGUUID(uuid.UUID(bookingID)))
	if err != nil {
		return fmt.Errorf("выборка позиций брони %s для билетов: %w", uuid.UUID(bookingID), err)
	}
	defer rows.Close()

	seatToItem := make(map[domainModel.SeatID]pgtype.UUID)
	for rows.Next() {
		var (
			itemID pgtype.UUID
			seatID pgtype.UUID
		)
		if err = rows.Scan(&itemID, &seatID); err != nil {
			return fmt.Errorf("чтение позиции брони %s: %w", uuid.UUID(bookingID), err)
		}
		seatToItem[domainModel.SeatID(pg.FromPGUUID(seatID))] = itemID
	}
	if err = rows.Err(); err != nil {
		return fmt.Errorf("итерация по позициям брони %s: %w", uuid.UUID(bookingID), err)
	}

	ticketIDs := make([]pgtype.UUID, 0, len(tickets))
	orderItemIDs := make([]pgtype.UUID, 0, len(tickets))
	statuses := make([]string, 0, len(tickets))
	seenSeats := make(map[domainModel.SeatID]struct{}, len(tickets))
	for _, t := range tickets {
		if t == nil {
			return fmt.Errorf("%w: пустой билет", domainModel.ErrInvalidValue)
		}
		if _, ok := seenSeats[t.SeatID]; ok {
			return fmt.Errorf("%w: повторяющийся билет на место %s", domainModel.ErrInvalidValue, uuid.UUID(t.SeatID))
		}
		seenSeats[t.SeatID] = struct{}{}
		itemID, ok := seatToItem[t.SeatID]
		if !ok {
			return fmt.Errorf("%w: место %s не принадлежит брони %s", domainModel.ErrNotFound, uuid.UUID(t.SeatID), uuid.UUID(bookingID))
		}
		ticketIDs = append(ticketIDs, pg.ToPGUUID(uuid.UUID(t.ID)))
		orderItemIDs = append(orderItemIDs, itemID)
		statuses = append(statuses, string(t.Status))
	}

	const insert = `
		INSERT INTO tickets (id, order_item_id, status)
		SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::text[])
	`
	if _, err = tx.Exec(ctx, insert, ticketIDs, orderItemIDs, statuses); err != nil {
		return fmt.Errorf("вставка билетов брони %s: %w", uuid.UUID(bookingID), err)
	}
	return nil
}

package eventrepo

import (
	"context"
	"fmt"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	pgbase "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func (r *Repository) queryEventsWithSeats(ctx context.Context, query string, args ...any) ([]*domainModel.Event, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("выборка мероприятий: %w", err)
	}
	defer rows.Close()

	events := make([]*domainModel.Event, 0)
	eventIDs := make([]domainModel.EventID, 0)
	for rows.Next() {
		event, scanErr := scanEventRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("чтение строки мероприятия: %w", scanErr)
		}
		events = append(events, event)
		eventIDs = append(eventIDs, event.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("итерация по мероприятиям: %w", err)
	}

	if len(events) == 0 {
		return events, nil
	}

	seatsByEvent, err := r.loadSeatsForEvents(ctx, eventIDs)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		ev.Seats = seatsByEvent[ev.ID]
		ev.Capacity = len(ev.Seats)
	}

	return events, nil
}

// queryAfishaEvents отличается от queryEventsWithSeats только дополнительной колонкой
// COUNT(*) OVER(), из которой берётся общее количество строк до limit/offset.
func (r *Repository) queryAfishaEvents(ctx context.Context, query string, args ...any) ([]*domainModel.Event, int, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("выборка мероприятий: %w", err)
	}
	defer rows.Close()

	events := make([]*domainModel.Event, 0)
	eventIDs := make([]domainModel.EventID, 0)
	var total int
	for rows.Next() {
		event, rowTotal, scanErr := scanEventRowWithTotal(rows)
		if scanErr != nil {
			return nil, 0, fmt.Errorf("чтение строки мероприятия: %w", scanErr)
		}
		total = rowTotal
		events = append(events, event)
		eventIDs = append(eventIDs, event.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("итерация по мероприятиям: %w", err)
	}

	if len(events) == 0 {
		return events, 0, nil
	}

	seatsByEvent, err := r.loadSeatsForEvents(ctx, eventIDs)
	if err != nil {
		return nil, 0, err
	}
	for _, ev := range events {
		ev.Seats = seatsByEvent[ev.ID]
		ev.Capacity = len(ev.Seats)
	}

	return events, total, nil
}

func (r *Repository) loadSeatsForEvents(
	ctx context.Context,
	eventIDs []domainModel.EventID,
) (map[domainModel.EventID][]*domainModel.Seat, error) {
	result := make(map[domainModel.EventID][]*domainModel.Seat, len(eventIDs))
	if len(eventIDs) == 0 {
		return result, nil
	}

	pgIDs := make([]pgtype.UUID, len(eventIDs))
	for i, id := range eventIDs {
		pgIDs[i] = pgbase.ToPGUUID(uuid.UUID(id))
	}

	const query = `
		SELECT id, event_id, row_label, seat_number, price, status, expires_at
		FROM event_seats
		WHERE event_id = ANY($1)
		ORDER BY event_id, length(row_label), row_label, seat_number
	`

	rows, err := r.db.Query(ctx, query, pgIDs)
	if err != nil {
		return nil, fmt.Errorf("выборка мест мероприятий: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		seat, scanErr := scanSeatRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("чтение места мероприятия: %w", scanErr)
		}
		result[seat.EventID] = append(result[seat.EventID], &seat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("итерация по местам мероприятий: %w", err)
	}

	return result, nil
}

func insertEventSeats(ctx context.Context, tx pgx.Tx, event *domainModel.Event) error {
	if len(event.Seats) == 0 {
		return nil
	}

	n := len(event.Seats)
	ids := make([]pgtype.UUID, n)
	eventIDs := make([]pgtype.UUID, n)
	rows := make([]string, n)
	numbers := make([]int32, n)
	prices := make([]int32, n)
	statuses := make([]string, n)
	expires := make([]pgtype.Timestamptz, n)

	pgEventID := pgbase.ToPGUUID(uuid.UUID(event.ID))
	for i, seat := range event.Seats {
		if seat == nil {
			return fmt.Errorf("%w: пустой элемент в списке мест", domainModel.ErrInvalidValue)
		}
		seatNum, err := pgbase.ParseSeatNumber(seat.Number)
		if err != nil {
			return err
		}
		price, err := pgbase.MoneyToInt32(seat.Price)
		if err != nil {
			return err
		}

		ids[i] = pgbase.ToPGUUID(uuid.UUID(seat.ID))
		eventIDs[i] = pgEventID
		rows[i] = seat.Row
		numbers[i] = seatNum
		prices[i] = price
		statuses[i] = string(seat.Status)
		expires[i] = pgbase.NormalizeSeatExpires(seat.Status, seat.BookedUntil)
	}

	const query = `
		INSERT INTO event_seats (id, event_id, row_label, seat_number, price, status, expires_at)
		SELECT * FROM unnest(
			$1::uuid[],
			$2::uuid[],
			$3::text[],
			$4::int[],
			$5::int[],
			$6::text[],
			$7::timestamptz[]
		)
	`

	if _, err := tx.Exec(ctx, query, ids, eventIDs, rows, numbers, prices, statuses, expires); err != nil {
		return fmt.Errorf("вставка мест мероприятия %s: %w", uuid.UUID(event.ID), err)
	}
	return nil
}

func updateEventSeats(ctx context.Context, tx pgx.Tx, event *domainModel.Event) error {
	if len(event.Seats) == 0 {
		return nil
	}

	seen := make(map[domainModel.SeatID]struct{}, len(event.Seats))
	ids := make([]pgtype.UUID, 0, len(event.Seats))
	prices := make([]int32, 0, len(event.Seats))
	statuses := make([]string, 0, len(event.Seats))
	expires := make([]pgtype.Timestamptz, 0, len(event.Seats))

	for _, seat := range event.Seats {
		if seat == nil {
			return fmt.Errorf("%w: пустой элемент в списке мест", domainModel.ErrInvalidValue)
		}
		if _, ok := seen[seat.ID]; ok {
			continue
		}
		seen[seat.ID] = struct{}{}

		price, err := pgbase.MoneyToInt32(seat.Price)
		if err != nil {
			return err
		}

		ids = append(ids, pgbase.ToPGUUID(uuid.UUID(seat.ID)))
		prices = append(prices, price)
		statuses = append(statuses, string(seat.Status))
		expires = append(expires, pgbase.NormalizeSeatExpires(seat.Status, seat.BookedUntil))
	}

	const query = `
		UPDATE event_seats AS es
		SET price = u.price,
		    status = u.status,
		    expires_at = u.expires_at
		FROM unnest(
			$1::uuid[],
			$2::int[],
			$3::text[],
			$4::timestamptz[]
		) AS u(id, price, status, expires_at)
		WHERE es.id = u.id AND es.event_id = $5
	`

	tag, err := tx.Exec(ctx, query, ids, prices, statuses, expires, pgbase.ToPGUUID(uuid.UUID(event.ID)))
	if err != nil {
		return fmt.Errorf("обновление мест мероприятия %s: %w", uuid.UUID(event.ID), err)
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return fmt.Errorf(
			"%w: места мероприятия %s обновлены не полностью",
			domainModel.ErrNotFound, uuid.UUID(event.ID),
		)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEventRow(scanner rowScanner) (*domainModel.Event, error) {
	var (
		rawID      pgtype.UUID
		rawOwnerID pgtype.UUID
		title      string
		desc       string
		startsAt   time.Time
		endsAt     time.Time
		status     string
	)

	if err := scanner.Scan(&rawID, &rawOwnerID, &title, &desc, &startsAt, &endsAt, &status); err != nil {
		return nil, err
	}

	return eventFromRow(rawID, rawOwnerID, title, desc, startsAt, endsAt, status), nil
}

func scanEventRowWithTotal(scanner rowScanner) (*domainModel.Event, int, error) {
	var (
		rawID      pgtype.UUID
		rawOwnerID pgtype.UUID
		title      string
		desc       string
		startsAt   time.Time
		endsAt     time.Time
		status     string
		rawTotal   int64
	)

	if err := scanner.Scan(
		&rawID, &rawOwnerID, &title, &desc, &startsAt, &endsAt, &status, &rawTotal,
	); err != nil {
		return nil, 0, err
	}

	return eventFromRow(rawID, rawOwnerID, title, desc, startsAt, endsAt, status), int(rawTotal), nil
}

func eventFromRow(
	rawID, rawOwnerID pgtype.UUID,
	title, desc string,
	startsAt, endsAt time.Time,
	status string,
) *domainModel.Event {
	return &domainModel.Event{
		ID:          domainModel.EventID(pgbase.FromPGUUID(rawID)),
		OwnerID:     domainModel.UserID(pgbase.FromPGUUID(rawOwnerID)),
		Title:       title,
		Description: desc,
		StartTime:   startsAt,
		Duration:    endsAt.Sub(startsAt),
		Status:      domainModel.EventStatus(status),
	}
}

func scanSeatRow(scanner rowScanner) (domainModel.Seat, error) {
	var (
		rawID      pgtype.UUID
		rawEventID pgtype.UUID
		rowLabel   string
		seatNumber int32
		price      int32
		status     string
		expiresAt  pgtype.Timestamptz
	)

	if err := scanner.Scan(&rawID, &rawEventID, &rowLabel, &seatNumber, &price, &status, &expiresAt); err != nil {
		return domainModel.Seat{}, err
	}

	return domainModel.Seat{
		ID:          domainModel.SeatID(pgbase.FromPGUUID(rawID)),
		EventID:     domainModel.EventID(pgbase.FromPGUUID(rawEventID)),
		Row:         rowLabel,
		Number:      strconv.Itoa(int(seatNumber)),
		Price:       domainModel.Money(price),
		Status:      domainModel.SeatStatus(status),
		BookedUntil: pgbase.FromPGTimestamptz(expiresAt),
	}, nil
}

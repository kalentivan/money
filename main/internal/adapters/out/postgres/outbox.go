package postgres

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// OutboxRow — запись таблицы outbox, прочитанная relay-процессом.
//
// Это внутренний тип адаптера: в нём есть поля, которых нет в ports.Outbox
// (BIGINT id, available_at, attempts). ports.Outbox описывает событие до вставки,
// а не состояние строки в очереди.
type OutboxRow struct {
	ID          int64
	MessageID   uuid.UUID
	EventType   string
	Payload     []byte
	CreatedAt   time.Time
	AvailableAt time.Time
	Attempts    int32
}

const claimOutboxQuery = `
		SELECT id, message_id, message_type, payload, created_at, available_at, attempts
		FROM outbox
		WHERE published_at IS NULL AND available_at <= $1
		ORDER BY available_at, id
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`

const markOutboxPublishedQuery = `
		UPDATE outbox
		SET published_at = $1, attempts = attempts + 1
		WHERE id = $2 AND published_at IS NULL
	`

const markOutboxFailedQuery = `
		UPDATE outbox
		SET attempts = attempts + 1, available_at = $2
		WHERE id = $1 AND published_at IS NULL
	`

// ClaimOutboxBatch выбирает batch готовых к публикации событий.
//
// FOR UPDATE SKIP LOCKED позволяет нескольким репликам backend читать одну
// таблицу без блокировки друг друга: каждая строка попадает ровно одному
// relay-процессу. Транзакция существует только на время SELECT и коммитится
// до публикации в брокер — сетевой I/O не удерживает блокировки в БД.
func ClaimOutboxBatch(ctx context.Context, db DB, now time.Time, limit int) ([]OutboxRow, error) {
	if db == nil {
		return nil, fmt.Errorf("%w: db outbox не передан", domainModel.ErrInvalidValue)
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: размер batch'а outbox должен быть положительным", domainModel.ErrInvalidValue)
	}

	// Явная транзакция не нужна: блокировки FOR UPDATE SKIP LOCKED живут до
	// конца этого SELECT, а сеть/брокер не должны их удерживать.
	rows, err := db.Query(ctx, claimOutboxQuery, ToPGTimestamptz(&now), limit)
	if err != nil {
		return nil, fmt.Errorf("чтение outbox: %w", err)
	}

	result := make([]OutboxRow, 0, limit)
	for rows.Next() {
		row, err := scanOutboxRow(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("перебор outbox: %w", err)
	}
	rows.Close()

	return result, nil
}

func scanOutboxRow(row pgx.Row) (OutboxRow, error) {
	var (
		out       OutboxRow
		messageID pgtype.UUID
		createdAt pgtype.Timestamptz
		available pgtype.Timestamptz
	)

	err := row.Scan(
		&out.ID,
		&messageID,
		&out.EventType,
		&out.Payload,
		&createdAt,
		&available,
		&out.Attempts,
	)
	if err != nil {
		return OutboxRow{}, fmt.Errorf("сканирование outbox-записи: %w", err)
	}
	if !messageID.Valid {
		return OutboxRow{}, fmt.Errorf("%w: пустой message_id в outbox", domainModel.ErrInvalidValue)
	}
	if !createdAt.Valid || !available.Valid {
		return OutboxRow{}, fmt.Errorf("%w: пустой created_at/available_at в outbox", domainModel.ErrInvalidValue)
	}

	out.MessageID = uuid.UUID(messageID.Bytes)
	out.CreatedAt = createdAt.Time
	out.AvailableAt = available.Time
	return out, nil
}

// MarkOutboxPublished помечает событие опубликованным и увеличивает attempts.
// Повторный вызов для уже опубликованной записи — no-op: идемпотентность
// нужна, чтобы рестарт relay не ломал счётчик попыток.
func MarkOutboxPublished(ctx context.Context, db DB, id int64, publishedAt time.Time) error {
	if db == nil {
		return fmt.Errorf("%w: db outbox не передан", domainModel.ErrInvalidValue)
	}
	if id <= 0 {
		return fmt.Errorf("%w: некорректный id outbox-записи %d", domainModel.ErrInvalidValue, id)
	}

	if _, err := db.Exec(ctx, markOutboxPublishedQuery, ToPGTimestamptz(&publishedAt), id); err != nil {
		return fmt.Errorf("отметка публикации outbox %d: %w", id, err)
	}
	return nil
}

// MarkOutboxFailed увеличивает attempts и откладывает повторную публикацию.
func MarkOutboxFailed(ctx context.Context, db DB, id int64, nextAvailableAt time.Time) error {
	if db == nil {
		return fmt.Errorf("%w: db outbox не передан", domainModel.ErrInvalidValue)
	}
	if id <= 0 {
		return fmt.Errorf("%w: некорректный id outbox-записи %d", domainModel.ErrInvalidValue, id)
	}

	if _, err := db.Exec(ctx, markOutboxFailedQuery, id, ToPGTimestamptz(&nextAvailableAt)); err != nil {
		return fmt.Errorf("отметка ошибки публикации outbox %d: %w", id, err)
	}
	return nil
}

// NextOutboxAvailableAt считает время следующей попытки по экспоненциальному
// backoff: base * 2^(attempts-1) с ограничением max. attempts — уже
// увеличенный счётчик (после неудачной публикации).
func NextOutboxAvailableAt(attempts int32, base, max time.Duration, now time.Time) time.Time {
	if attempts <= 1 || base <= 0 {
		return now.Add(base).UTC()
	}

	delay := base
	for i := int32(1); i < attempts && i < 63; i++ {
		if max > 0 && delay >= max/2 {
			delay = max
			break
		}
		delay *= 2
	}
	if max > 0 && delay > max {
		delay = max
	}
	return now.Add(delay).UTC()
}

// InsertOutbox записывает событие transactional outbox в той же транзакции,
// что и изменение бизнес-состояния. Публикация в брокер выполняется relay-процессом.
func InsertOutbox(ctx context.Context, tx pgx.Tx, event *ports.Outbox) error {
	if event == nil {
		return fmt.Errorf("%w: outbox-событие не передано", domainModel.ErrInvalidValue)
	}

	const query = `
		INSERT INTO outbox (message_id, message_type, payload, created_at, available_at)
		VALUES ($1, $2, $3, $4, $4)
	`
	if _, err := tx.Exec(ctx, query,
		ToPGUUID(uuid.UUID(event.ID)),
		string(event.EventType),
		event.Payload,
		event.CreatedAt,
	); err != nil {
		return fmt.Errorf("вставка outbox-события %s: %w", uuid.UUID(event.ID), err)
	}
	return nil
}

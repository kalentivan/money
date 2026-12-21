package postgres_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/require"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func newOutboxMockPool(t *testing.T) pgxmock.PgxPoolIface {
	t.Helper()
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	t.Cleanup(func() { mock.Close() })
	return mock
}

func TestClaimOutboxBatch(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	messageID := uuid.New()
	payload := []byte(`{"booking_id":"b1"}`)

	mock := newOutboxMockPool(t)
	mock.ExpectQuery(`SELECT id, message_id, message_type, payload, created_at, available_at, attempts`).
		WithArgs(pgadapter.ToPGTimestamptz(&now), 5).
		WillReturnRows(pgxmock.NewRows([]string{
			"id", "message_id", "message_type", "payload", "created_at", "available_at", "attempts",
		}).AddRow(int64(42), pgadapter.ToPGUUID(messageID), "booking.created", payload, now.Add(-time.Minute), now, int32(2)))

	rows, err := pgadapter.ClaimOutboxBatch(context.Background(), mock, now, 5)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, int64(42), rows[0].ID)
	require.Equal(t, messageID, rows[0].MessageID)
	require.Equal(t, "booking.created", rows[0].EventType)
	require.Equal(t, payload, rows[0].Payload)
	require.Equal(t, now.Add(-time.Minute), rows[0].CreatedAt)
	require.Equal(t, now, rows[0].AvailableAt)
	require.Equal(t, int32(2), rows[0].Attempts)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestClaimOutboxBatch_QueryError(t *testing.T) {
	mock := newOutboxMockPool(t)
	mock.ExpectQuery(`FROM outbox`).
		WithArgs(pgxmock.AnyArg(), pgxmock.AnyArg()).
		WillReturnError(pgx.ErrNoRows)

	rows, err := pgadapter.ClaimOutboxBatch(context.Background(), mock, time.Now(), 10)
	require.Error(t, err)
	require.Empty(t, rows)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestClaimOutboxBatch_InvalidArgs(t *testing.T) {
	_, err := pgadapter.ClaimOutboxBatch(context.Background(), nil, time.Now(), 1)
	require.ErrorIs(t, err, domainModel.ErrInvalidValue)

	mock := newOutboxMockPool(t)
	_, err = pgadapter.ClaimOutboxBatch(context.Background(), mock, time.Now(), 0)
	require.ErrorIs(t, err, domainModel.ErrInvalidValue)
}

func TestMarkOutboxPublished(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	mock := newOutboxMockPool(t)
	mock.ExpectExec(`UPDATE outbox`).
		WithArgs(pgadapter.ToPGTimestamptz(&now), int64(7)).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))

	require.NoError(t, pgadapter.MarkOutboxPublished(context.Background(), mock, 7, now))
	require.NoError(t, mock.ExpectationsWereMet())

	// Повторный вызов для уже опубликованной записи не должен падать.
	mock.ExpectExec(`UPDATE outbox`).
		WithArgs(pgadapter.ToPGTimestamptz(&now), int64(7)).
		WillReturnResult(pgxmock.NewResult("UPDATE", 0))
	require.NoError(t, pgadapter.MarkOutboxPublished(context.Background(), mock, 7, now))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMarkOutboxFailed(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	next := now.Add(time.Minute)

	mock := newOutboxMockPool(t)
	mock.ExpectExec(`UPDATE outbox`).
		WithArgs(int64(9), pgadapter.ToPGTimestamptz(&next)).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))

	require.NoError(t, pgadapter.MarkOutboxFailed(context.Background(), mock, 9, next))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMarkOutboxInvalidArgs(t *testing.T) {
	require.ErrorIs(t,
		pgadapter.MarkOutboxPublished(context.Background(), nil, 1, time.Now()),
		domainModel.ErrInvalidValue,
	)
	require.ErrorIs(t,
		pgadapter.MarkOutboxFailed(context.Background(), nil, 1, time.Now()),
		domainModel.ErrInvalidValue,
	)

	mock := newOutboxMockPool(t)
	require.ErrorIs(t,
		pgadapter.MarkOutboxPublished(context.Background(), mock, 0, time.Now()),
		domainModel.ErrInvalidValue,
	)
	require.ErrorIs(t,
		pgadapter.MarkOutboxFailed(context.Background(), mock, -1, time.Now()),
		domainModel.ErrInvalidValue,
	)
}

func TestNextOutboxAvailableAt(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	base := time.Second
	maxBackoff := 10 * time.Second

	tests := []struct {
		name     string
		attempts int32
		want     time.Duration
	}{
		{name: "first attempt", attempts: 1, want: time.Second},
		{name: "zero attempts", attempts: 0, want: time.Second},
		{name: "second attempt", attempts: 2, want: 2 * time.Second},
		{name: "third attempt", attempts: 3, want: 4 * time.Second},
		{name: "capped", attempts: 10, want: 10 * time.Second},
		{name: "huge attempts", attempts: 1_000_000, want: 10 * time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := pgadapter.NextOutboxAvailableAt(tc.attempts, base, maxBackoff, now)
			require.Equal(t, now.Add(tc.want), got)
		})
	}
}

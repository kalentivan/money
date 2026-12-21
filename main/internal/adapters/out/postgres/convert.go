package postgres

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

const PgErrExclusionViolation = "23P01"

func ToPGUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte(id), Valid: true}
}

func FromPGUUID(id pgtype.UUID) uuid.UUID {
	return uuid.UUID(id.Bytes)
}

func ToPGTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{Valid: false}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func FromPGTimestamptz(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	t := ts.Time
	return &t
}

func PgErrCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func ParseSeatNumber(number string) (int32, error) {
	n, err := strconv.Atoi(number)
	if err != nil || n <= 0 || n > math.MaxInt32 {
		return 0, fmt.Errorf("%w: некорректный номер места %q", domainModel.ErrInvalidValue, number)
	}
	return int32(n), nil
}

func MoneyToInt32(m domainModel.Money) (int32, error) {
	if m < 0 || m > math.MaxInt32 {
		return 0, fmt.Errorf("%w: сумма %d вне допустимого диапазона", domainModel.ErrInvalidValue, m)
	}
	return int32(m), nil
}

// NormalizeSeatExpires приводит expires_at к инварианту CHECK-ограничения event_seats:
// expires_at заполнен только при status = 'booked', иначе NULL.
func NormalizeSeatExpires(status domainModel.SeatStatus, bookedUntil *time.Time) pgtype.Timestamptz {
	if status != domainModel.SeatStatusBooked {
		return pgtype.Timestamptz{Valid: false}
	}
	return ToPGTimestamptz(bookedUntil)
}

package ports

import (
	"context"
	"time"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type UserRepository interface {
	GetByID(ctx context.Context, id domainModel.UserID) (*domainModel.User, error)
}

// BookingRepository определяет контракт для работы с бронированиями
type BookingRepository interface {
	// CreateWithOutbox атомарно бронирует места (или место) и записывает событие в outbox в одной транзакции
	CreateWithOutbox(ctx context.Context, booking *domainModel.Booking, event *Outbox) error

	// GetByID возвращает информацию о брони по ID
	GetByID(ctx context.Context, id domainModel.BookingID) (*domainModel.Booking, error)

	// GetByUser возвращает брони клиента
	GetByUser(ctx context.Context, userID domainModel.UserID) ([]*domainModel.Booking, error)

	CountActiveByUser(ctx context.Context, userID domainModel.UserID) (int, error)

	// UpdateWithOutbox атомарно обновляет статус брони и записывает событие в outbox
	UpdateWithOutbox(ctx context.Context, booking *domainModel.Booking, event *Outbox) error

	// GetExpiredPendingBookings возвращает просроченные брони
	GetExpiredPendingBookings(ctx context.Context, now time.Time, limit int) ([]*domainModel.Booking, error)

	// Release снимает просроченную бронь
	Release(ctx context.Context, id domainModel.BookingID) error

	// GetEventAndStatus возвращает брони мест мероприятия со статусом
	GetByEventAndStatus(ctx context.Context, eventID domainModel.EventID, status domainModel.BookingStatus) ([]*domainModel.Booking, error)
}

// EventRepository определяет контракт для работы с мероприятиями
type EventRepository interface {
	GetByID(ctx context.Context, id domainModel.EventID) (*domainModel.Event, error)
	// GetActiveAfter активные мероприятия для афиши
	GetActiveAfter(ctx context.Context, t time.Time) ([]*domainModel.Event, error) // для афиши
	// GetByOwner мероприятия организатора (для панели организатора)
	GetByOwner(ctx context.Context, ownerID domainModel.UserID) ([]*domainModel.Event, error)

	// CreateWithOverlapCheck атомарно создаёт мероприятие с проверкой пересечений на уровне БД.
	// Реализация должна использовать SQL-запрос для проверки пересечений:
	// SELECT COUNT(*) FROM events WHERE room_id = $1 AND
	//   (start_time < $3 AND (start_time + duration) > $2)
	// Если пересечений нет, вставляет мероприятие.
	// Всё в одной транзакции с блокировкой (SELECT ... FOR UPDATE или SERIALIZABLE).
	CreateWithOverlapCheck(ctx context.Context, event *domainModel.Event) error

	// MarkAsOccupy помечает место как проданное
	MarkAsOccupy(ctx context.Context, seats []domainModel.SeatID) error

	// Save сохранить изменения
	Save(ctx context.Context, event *domainModel.Event) error
}

type SeatRepository interface {
	GetByID(ctx context.Context, id domainModel.SeatID) (*domainModel.Seat, error)

	// ReleaseAllByEvent снять брони с мест
	ReleaseAllByEvent(ctx context.Context, id domainModel.EventID) error
}

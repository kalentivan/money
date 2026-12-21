package ports

import (
	"context"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type UserRepository interface {
	GetByID(ctx context.Context, id model.UserID) (*model.User, error)
}

// BookingRepository определяет контракт для работы с бронированиями
type BookingRepository interface {
	// CreateWithOutbox атомарно бронирует места (или место) и записывает событие в outbox в одной транзакции
	CreateWithOutbox(ctx context.Context, booking *model.Booking, event *Outbox) error

	// GetByID возвращает информацию о брони по ID
	GetByID(ctx context.Context, id model.BookingID) (*model.Booking, error)

	// GetByUser возвращает брони клиента
	GetByUser(ctx context.Context, userID model.UserID) ([]*model.Booking, error)

	CountActiveByUser(ctx context.Context, userID model.UserID) (int, error)

	// UpdateWithOutbox атомарно сохраняет состояние брони и записывает событие в outbox.
	// Метод используется и для смены статуса, и для записи события без изменения статуса
	// (например, booking.pay.request при инициировании оплаты).
	UpdateWithOutbox(ctx context.Context, booking *model.Booking, event *Outbox) error

	// CancelWithOutbox атомарно отменяет бронь, освобождает места этой брони и записывает событие в outbox.
	// Реализация должна выполняться в одной транзакции и освобождать только места, связанные с бронью,
	// не затрагивая уже проданные места.
	CancelWithOutbox(ctx context.Context, booking *model.Booking, event *Outbox) error

	// SavePaymentResultWithOutbox атомарно сохраняет итог подтверждения оплаты:
	//   - для paid: переводит бронь в paid, помечает места occupy и создаёт билеты;
	//   - для failed: переводит бронь в failed без создания билетов (холд истёк);
	//   - записывает событие outbox в той же транзакции.
	//
	// Реализация обязана вставить запись в inbox (consumer + message_id) в той же
	// транзакции и при конфликте вернуть ports.ErrAlreadyProcessed, не меняя данные.
	// Дополнительно реализация обязана заблокировать строку брони (SELECT ... FOR UPDATE)
	// и, если на момент блокировки бронь уже оплачена, вернуть model.ErrBookingAlreadyPaid,
	// не создавая повторных билетов. Уникальный индекс по месту билета — последняя линия защиты.
	SavePaymentResultWithOutbox(
		ctx context.Context,
		msg InboxMessage,
		booking *model.Booking,
		tickets []*model.Ticket,
		event *Outbox,
	) error

	// GetTicketsByBookingID возвращает билеты указанной брони.
	//
	// Связь билета с бронью существует только в БД (tickets → order_items → orders),
	// поэтому реализация обязана вернуть только билеты этой брони.
	GetTicketsByBookingID(ctx context.Context, bookingID model.BookingID) ([]*model.Ticket, error)

	// ConfirmRefundWithOutbox атомарно применяет подтверждённый шлюзом возврат:
	//   - фиксирует message_id в inbox; при конфликте возвращает ports.ErrAlreadyProcessed;
	//   - переводит бронь в refunded (из paid или failed);
	//   - переводит билеты valid в refunded;
	//   - освобождает места этой брони (occupy/booked → free, BookedUntil = nil);
	//   - записывает outbox-событие в той же транзакции.
	//
	// Реализация обязана заблокировать строки брони и её билетов (SELECT ... FOR UPDATE).
	// Если бронь уже refunded, вернуть model.ErrBookingRefundAlreadyConfirmed,
	// а если билет уже used/refunded — model.ErrTicketCannotBeRefund, не меняя данные.
	ConfirmRefundWithOutbox(
		ctx context.Context,
		msg InboxMessage,
		booking *model.Booking,
		tickets []*model.Ticket,
		event *Outbox,
	) error

	// GetExpiredPendingBookings возвращает просроченные брони
	GetExpiredPendingBookings(ctx context.Context, now time.Time, limit int) ([]*model.Booking, error)

	// Release снимает просроченную бронь
	Release(ctx context.Context, id model.BookingID) error

	// GetEventAndStatus возвращает брони мест мероприятия со статусом
	GetByEventAndStatus(ctx context.Context, eventID model.EventID, status model.BookingStatus) ([]*model.Booking, error)
}

// EventRepository определяет контракт для работы с мероприятиями
type EventRepository interface {
	GetByID(ctx context.Context, id model.EventID) (*model.Event, error)
	// GetActiveAfter возвращает страницу запланированных мероприятий, начинающихся после t,
	// и общее количество мероприятий, удовлетворяющих фильтру (для афиши).
	GetActiveAfter(ctx context.Context, t time.Time, limit, offset int) ([]*model.Event, int, error)
	// GetByOwner мероприятия организатора (для панели организатора)
	GetByOwner(ctx context.Context, ownerID model.UserID) ([]*model.Event, error)

	// CreateWithOverlapCheck атомарно создаёт мероприятие с проверкой пересечений на уровне БД.
	// Реализация должна использовать SQL-запрос для проверки пересечений:
	// SELECT COUNT(*) FROM events WHERE
	//   (start_time < $1 AND (start_time + duration) > $2)
	// Если пересечений нет, вставляет мероприятие.
	// Всё в одной транзакции с блокировкой (SELECT ... FOR UPDATE или SERIALIZABLE).
	CreateWithOverlapCheck(ctx context.Context, event *model.Event) error

	// MarkAsOccupy помечает место как проданное
	MarkAsOccupy(ctx context.Context, seats []model.SeatID) error

	// Save сохранить изменения
	Save(ctx context.Context, event *model.Event) error
}

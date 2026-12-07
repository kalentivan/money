package event

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type CancelInput struct {
	OwnerID model.UserID
	EventID model.EventID

	// Now передаётся явно для детерминированности в тестах.
	// Если поле не заполнено, используется текущее время.
	Now time.Time
}

// BookingCancelledPayload — payload outbox-события booking.cancelled,
// которое публикуется при отмене мероприятия организатором.
type BookingCancelledPayload struct {
	BookingID   string              `json:"booking_id"`
	UserID      string              `json:"user_id"`
	EventID     string              `json:"event_id"`
	SeatIDs     []string            `json:"seat_ids"`
	Status      model.BookingStatus `json:"status"`
	CancelledAt time.Time           `json:"cancelled_at"`
}

type CancelUseCase struct {
	eventRepo   ports.EventRepository
	bookingRepo ports.BookingRepository
	userRepo    ports.UserRepository
}

func NewCancelUseCase(
	er ports.EventRepository,
	br ports.BookingRepository,
	ur ports.UserRepository,
) *CancelUseCase {
	return &CancelUseCase{
		eventRepo:   er,
		bookingRepo: br,
		userRepo:    ur,
	}
}

func (uc *CancelUseCase) Execute(ctx context.Context, in CancelInput) error {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return err
	}
	if user.Role != model.RoleOwner {
		return model.ErrForbidden
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return err
	}
	if event.OwnerID != in.OwnerID {
		return model.ErrForbidden
	}

	if err := event.Cancel(now); err != nil {
		return err
	}

	// 1. Отменяем все неоплаченные брони.
	pendingBookings, err := uc.bookingRepo.GetByEventAndStatus(ctx, in.EventID, model.BookingStatusPending)
	if err != nil {
		return err
	}
	for _, b := range pendingBookings {
		if err := b.Cancel(); err != nil {
			return fmt.Errorf("отмена брони %s: %w", uuid.UUID(b.ID), err)
		}
		outbox, err := buildBookingCancelledOutbox(b, now)
		if err != nil {
			return err
		}
		if err := uc.bookingRepo.UpdateWithOutbox(ctx, b, outbox); err != nil {
			return err
		}
	}

	// 2. Освобождаем места мероприятия: Seat — часть агрегата Event,
	// поэтому состояние мест меняем через мероприятие и сохраняем его целиком.
	event.ReleaseSeats()

	// 3. Сохраняем отменённое мероприятие вместе с местами.
	if err := uc.eventRepo.Save(ctx, event); err != nil {
		return err
	}

	// 4. Оплаченные брони остаются в статусе paid — инициируем возврат через платёжный шлюз.
	// Это делает отдельный use-case / outbox-событие EventCancelled, чтобы не тянуть gateway сюда.
	// Ниже — псевдо-публикация доменного события через outbox.
	// (Конкретный механизм outbox — задача инфраструктуры.)

	return nil
}

// buildBookingCancelledOutbox собирает событие booking.cancelled для отменённой брони.
func buildBookingCancelledOutbox(booking *model.Booking, now time.Time) (*ports.Outbox, error) {
	seatIDs := make([]string, 0, len(booking.Seats))
	for _, seat := range booking.Seats {
		seatIDs = append(seatIDs, uuid.UUID(seat.ID).String())
	}

	payload, err := json.Marshal(BookingCancelledPayload{
		BookingID:   uuid.UUID(booking.ID).String(),
		UserID:      uuid.UUID(booking.UserID).String(),
		EventID:     uuid.UUID(booking.EventID).String(),
		SeatIDs:     seatIDs,
		Status:      booking.Status,
		CancelledAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.cancelled: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingCancelled, payload, now), nil
}

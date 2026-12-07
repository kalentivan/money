package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// CancelInput — входные данные сценария отмены брони.
//
// Now передаётся явно для детерминированности времени outbox-события в тестах.
// Если поле не заполнено, используется текущее время.
type CancelInput struct {
	UserID    model.UserID
	BookingID model.BookingID
	Now       time.Time
}

// CancelledPayload — payload outbox-события booking.cancelled.
type CancelledPayload struct {
	BookingID   string              `json:"booking_id"`
	UserID      string              `json:"user_id"`
	EventID     string              `json:"event_id"`
	SeatIDs     []string            `json:"seat_ids"`
	Status      model.BookingStatus `json:"status"`
	CancelledAt time.Time           `json:"cancelled_at"`
}

// CancelUseCase отменяет неоплаченную бронь клиента.
//
// Атомарность смены статуса, освобождения мест и записи outbox-события
// обеспечивает BookingRepository.CancelWithOutbox: usecase проверяет доступ,
// выполняет доменный переход и передаёт результат в репозиторий одной операцией.
type CancelUseCase struct {
	bookingRepo ports.BookingRepository
	userRepo    ports.UserRepository
}

func NewCancelUseCase(br ports.BookingRepository, ur ports.UserRepository) *CancelUseCase {
	return &CancelUseCase{
		bookingRepo: br,
		userRepo:    ur,
	}
}

// Execute отменяет бронь клиента и освобождает её места.
func (uc *CancelUseCase) Execute(ctx context.Context, in CancelInput) (*model.Booking, error) {
	now := uc.normalizeNow(in.Now)

	if err := uc.authorizeClient(ctx, in.UserID); err != nil {
		return nil, err
	}

	booking, err := uc.loadOwnedBooking(ctx, in)
	if err != nil {
		return nil, err
	}

	if err := uc.applyCancellation(booking); err != nil {
		return nil, err
	}

	outbox, err := uc.buildOutbox(booking, now)
	if err != nil {
		return nil, err
	}

	if err := uc.persistCancellation(ctx, booking, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

func (uc *CancelUseCase) normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func (uc *CancelUseCase) authorizeClient(ctx context.Context, userID model.UserID) error {
	user, err := uc.userRepo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return model.ErrNotFound
	}
	if user.Role != model.RoleClient {
		return model.ErrForbidden
	}
	return nil
}

func (uc *CancelUseCase) loadOwnedBooking(ctx context.Context, in CancelInput) (*model.Booking, error) {
	booking, err := uc.bookingRepo.GetByID(ctx, in.BookingID)
	if err != nil {
		return nil, err
	}
	if booking == nil {
		return nil, model.ErrNotFound
	}
	if booking.UserID != in.UserID {
		// Не раскрываем существование чужой брони.
		return nil, model.ErrNotFound
	}
	return booking, nil
}

func (uc *CancelUseCase) applyCancellation(booking *model.Booking) error {
	return booking.Cancel()
}

func (uc *CancelUseCase) buildOutbox(booking *model.Booking, now time.Time) (*ports.Outbox, error) {
	payload, err := json.Marshal(CancelledPayload{
		BookingID:   uuid.UUID(booking.ID).String(),
		UserID:      uuid.UUID(booking.UserID).String(),
		EventID:     uuid.UUID(booking.EventID).String(),
		SeatIDs:     seatIDsToStrings(booking.Seats),
		Status:      booking.Status,
		CancelledAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.cancelled: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingCancelled, payload, now), nil
}

func (uc *CancelUseCase) persistCancellation(ctx context.Context, booking *model.Booking, outbox *ports.Outbox) error {
	return uc.bookingRepo.CancelWithOutbox(ctx, booking, outbox)
}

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

// PayInput — входные данные сценария инициирования оплаты брони.
//
// Now передаётся явно для детерминированности времени outbox-события в тестах.
// Если поле не заполнено, используется текущее время.
type PayInput struct {
	UserID    model.UserID
	BookingID model.BookingID
	Now       time.Time
}

// PayRequestPayload — payload outbox-события booking.pay.request.
//
// IdempotencyKey одинаков для всех запросов оплаты одной брони: платёжный сервис
// должен дедуплицировать списание по этому ключу.
type PayRequestPayload struct {
	BookingID      string              `json:"booking_id"`
	UserID         string              `json:"user_id"`
	EventID        string              `json:"event_id"`
	SeatIDs        []string            `json:"seat_ids"`
	TotalPrice     model.Money         `json:"total_price"`
	Status         model.BookingStatus `json:"status"`
	ExpiresAt      time.Time           `json:"expires_at"`
	IdempotencyKey string              `json:"idempotency_key"`
	RequestedAt    time.Time           `json:"requested_at"`
}

// PayUseCase инициирует оплату брони клиента.
//
// Usecase не списывает деньги и не переводит бронь в paid: он лишь проверяет
// доступ и срок холда, после чего атомарно записывает outbox-событие
// booking.pay.request. Фактическую оплату выполняет отдельный сервис,
// а подтверждение оплаты и выдачу билетов обрабатывает отдельный usecase.
type PayUseCase struct {
	bookingRepo ports.BookingRepository
	userRepo    ports.UserRepository
}

func NewPayUseCase(br ports.BookingRepository, ur ports.UserRepository) *PayUseCase {
	return &PayUseCase{
		bookingRepo: br,
		userRepo:    ur,
	}
}

// Execute проверяет бронь и записывает заявку на оплату в outbox.
func (uc *PayUseCase) Execute(ctx context.Context, in PayInput) (*model.Booking, error) {
	now := uc.normalizeNow(in.Now)

	if err := uc.authorizeClient(ctx, in.UserID); err != nil {
		return nil, err
	}

	booking, err := uc.loadOwnedBooking(ctx, in)
	if err != nil {
		return nil, err
	}

	if err := uc.ensurePayable(booking, now); err != nil {
		return nil, err
	}

	outbox, err := uc.buildOutbox(booking, now)
	if err != nil {
		return nil, err
	}

	if err := uc.persistPaymentRequest(ctx, booking, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

func (uc *PayUseCase) normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func (uc *PayUseCase) authorizeClient(ctx context.Context, userID model.UserID) error {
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

func (uc *PayUseCase) loadOwnedBooking(ctx context.Context, in PayInput) (*model.Booking, error) {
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

func (uc *PayUseCase) ensurePayable(booking *model.Booking, now time.Time) error {
	if booking.Status != model.BookingStatusPending {
		return fmt.Errorf("%w: бронь не активна", model.ErrBookingPay)
	}
	// Момент ExpiresAt уже считается истёкшим, как и в Booking.Pay.
	if !now.Before(booking.ExpiresAt) {
		return model.ErrBookingExpired
	}
	return nil
}

func (uc *PayUseCase) buildOutbox(booking *model.Booking, now time.Time) (*ports.Outbox, error) {
	bookingID := uuid.UUID(booking.ID).String()

	payload, err := json.Marshal(PayRequestPayload{
		BookingID:      bookingID,
		UserID:         uuid.UUID(booking.UserID).String(),
		EventID:        uuid.UUID(booking.EventID).String(),
		SeatIDs:        seatIDsToStrings(booking.Seats),
		TotalPrice:     booking.TotalPrice,
		Status:         booking.Status,
		ExpiresAt:      booking.ExpiresAt,
		IdempotencyKey: bookingID,
		RequestedAt:    now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.pay.request: %w", err)
	}

	return ports.NewOutboxAt(ports.OutboxBookingPayRequest, payload, now), nil
}

func (uc *PayUseCase) persistPaymentRequest(
	ctx context.Context,
	booking *model.Booking,
	outbox *ports.Outbox,
) error {
	// Статус брони не меняется: событие фиксируется в той же транзакции,
	// что и текущее состояние заказа.
	return uc.bookingRepo.UpdateWithOutbox(ctx, booking, outbox)
}

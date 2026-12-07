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

// ApplyPromoCodeInput — входные данные сценария применения промокода к брони.
//
// Now передаётся явно для детерминированности времени outbox-события в тестах.
// Если поле не заполнено, используется текущее время.
type ApplyPromoCodeInput struct {
	UserID    model.UserID
	BookingID model.BookingID
	PromoCode string
	Now       time.Time
}

// PromoAppliedPayload — payload outbox-события booking.promo.applied.
type PromoAppliedPayload struct {
	BookingID       string              `json:"booking_id"`
	UserID          string              `json:"user_id"`
	EventID         string              `json:"event_id"`
	PromoCode       string              `json:"promo_code"`
	DiscountPercent int                 `json:"discount_percent"`
	TotalPrice      model.Money         `json:"total_price"`
	Status          model.BookingStatus `json:"status"`
	AppliedAt       time.Time           `json:"applied_at"`
}

// PromoDeniedPayload — payload outbox-события booking.promo.denied.
// Событие фиксирует израсходованную попытку применения промокода: повторная
// попытка для этой брони должна быть отклонена доменом.
type PromoDeniedPayload struct {
	BookingID  string              `json:"booking_id"`
	UserID     string              `json:"user_id"`
	EventID    string              `json:"event_id"`
	PromoCode  string              `json:"promo_code"`
	TotalPrice model.Money         `json:"total_price"`
	Status     model.BookingStatus `json:"status"`
	DeniedAt   time.Time           `json:"denied_at"`
}

// ApplyPromoCodeUseCase применяет промокод к брони клиента.
//
// Пересчёт цены выполняет доменная модель Booking.ApplyPromoCode. Usecase
// проверяет доступ, проверяет срок холда, вызывает домен и атомарно сохраняет
// результат через UpdateWithOutbox. Даже отказ по случайности (домен выставляет
// PromoCodeDenied и возвращает ошибку) сохраняется, чтобы попытка не могла быть
// переиграна до успешного применения.
type ApplyPromoCodeUseCase struct {
	bookingRepo ports.BookingRepository
	userRepo    ports.UserRepository
	random      model.RandomGenerator
}

func NewApplyPromoCodeUseCase(
	br ports.BookingRepository,
	ur ports.UserRepository,
	random model.RandomGenerator,
) *ApplyPromoCodeUseCase {
	return &ApplyPromoCodeUseCase{
		bookingRepo: br,
		userRepo:    ur,
		random:      random,
	}
}

// Execute применяет промокод к своей pending-брони и сохраняет пересчитанную цену.
func (uc *ApplyPromoCodeUseCase) Execute(ctx context.Context, in ApplyPromoCodeInput) (*model.Booking, error) {
	now := uc.normalizeNow(in.Now)

	if err := uc.authorizeClient(ctx, in.UserID); err != nil {
		return nil, err
	}

	booking, err := uc.loadOwnedBooking(ctx, in)
	if err != nil {
		return nil, err
	}

	if err := uc.ensureApplicable(booking, now); err != nil {
		return nil, err
	}

	prevPromoCode := booking.PromoCode
	applyErr := booking.ApplyPromoCode(in.PromoCode, uc.random)
	if applyErr != nil {
		// Домен возвращает ошибку и при отказе по случайности, но при этом
		// помечает бронь PromoCodeDenied. Сохраняем только переход "не было попытки -> отказ",
		// чтобы попытку нельзя было переиграть; повтор после уже зафиксированного отказа
		// не должен создавать второй outbox.
		if prevPromoCode != "" || booking.PromoCode != model.PromoCodeDenied {
			return nil, applyErr
		}

		outbox, err := uc.buildDeniedOutbox(booking, in.PromoCode, now)
		if err != nil {
			return nil, err
		}
		if err := uc.bookingRepo.UpdateWithOutbox(ctx, booking, outbox); err != nil {
			return nil, err
		}
		return nil, applyErr
	}

	outbox, err := uc.buildAppliedOutbox(booking, now)
	if err != nil {
		return nil, err
	}
	if err := uc.bookingRepo.UpdateWithOutbox(ctx, booking, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

func (uc *ApplyPromoCodeUseCase) normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func (uc *ApplyPromoCodeUseCase) authorizeClient(ctx context.Context, userID model.UserID) error {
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

func (uc *ApplyPromoCodeUseCase) loadOwnedBooking(ctx context.Context, in ApplyPromoCodeInput) (*model.Booking, error) {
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

func (uc *ApplyPromoCodeUseCase) ensureApplicable(booking *model.Booking, now time.Time) error {
	if booking.Status != model.BookingStatusPending {
		return fmt.Errorf("%w: бронь не активна", model.ErrBookingApplyPromo)
	}
	// Граница ExpiresAt уже считается истёкшей, как в Booking.Pay/IsExpired.
	if !now.Before(booking.ExpiresAt) {
		return model.ErrBookingExpired
	}
	return nil
}

func (uc *ApplyPromoCodeUseCase) buildAppliedOutbox(booking *model.Booking, now time.Time) (*ports.Outbox, error) {
	payload, err := json.Marshal(PromoAppliedPayload{
		BookingID:       uuid.UUID(booking.ID).String(),
		UserID:          uuid.UUID(booking.UserID).String(),
		EventID:         uuid.UUID(booking.EventID).String(),
		PromoCode:       booking.PromoCode,
		DiscountPercent: booking.DiscountPercent,
		TotalPrice:      booking.TotalPrice,
		Status:          booking.Status,
		AppliedAt:       now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.promo.applied: %w", err)
	}
	return ports.NewOutboxAt(ports.OutboxBookingPromoApplied, payload, now), nil
}

func (uc *ApplyPromoCodeUseCase) buildDeniedOutbox(
	booking *model.Booking,
	requestedCode string,
	now time.Time,
) (*ports.Outbox, error) {
	payload, err := json.Marshal(PromoDeniedPayload{
		BookingID:  uuid.UUID(booking.ID).String(),
		UserID:     uuid.UUID(booking.UserID).String(),
		EventID:    uuid.UUID(booking.EventID).String(),
		PromoCode:  requestedCode,
		TotalPrice: booking.TotalPrice,
		Status:     booking.Status,
		DeniedAt:   now,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.promo.denied: %w", err)
	}
	return ports.NewOutboxAt(ports.OutboxBookingPromoDenied, payload, now), nil
}

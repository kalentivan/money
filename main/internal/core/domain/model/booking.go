package model

import (
	"errors"
	"fmt"
	"github.com/google/uuid"
	"time"
)

var (
	ErrBookingCannotBeCreated = errors.New("ошибка при оформлении бронировании")
	ErrBookingApplyPromo      = errors.New("ошибка при использовании промо кода")
	ErrBookingPay             = errors.New("ошибка при оплате брони")
	ErrBookingExpired         = errors.New("срок бронирования истёк")
	ErrBookingCancel          = errors.New("ошибка при отмене брони")

	// ErrBookingAlreadyPaid — подтверждение оплаты пришло повторно.
	// Ошибка терминальная: сообщение можно подтверждать (ack) без повторной выдачи билетов.
	ErrBookingAlreadyPaid = errors.New("бронь уже оплачена")
	// ErrBookingNotPayable — бронь в статусе, в котором оплату нельзя применить
	// (например, отменена или уже помечена как failed).
	ErrBookingNotPayable = errors.New("бронь нельзя оплатить в текущем статусе")

	// ErrBookingNotRefundable — бронь в статусе, в котором возврат невозможен
	// (не оплачена или отменена до оплаты).
	ErrBookingNotRefundable = errors.New("бронь нельзя вернуть в текущем статусе")
	// ErrBookingRefundAlreadyConfirmed — шлюз повторно прислал подтверждение возврата.
	// Ошибка терминальная: сообщение можно подтверждать (ack) без повторного возврата.
	ErrBookingRefundAlreadyConfirmed = errors.New("возврат денег уже подтверждён")
	// ErrRefundAmountMismatch — сумма из события шлюза не совпадает с суммой брони.
	// Ошибка терминальная: состояние требует ручного разбора.
	ErrRefundAmountMismatch = errors.New("сумма возврата не совпадает с суммой брони")
)

type BookingID uuid.UUID

type BookingStatus string

const (
	BookingStatusPending   BookingStatus = "pending"   // Бронь активна
	BookingStatusPaid      BookingStatus = "paid"      // Бронь успешно оплачена
	BookingStatusCancelled BookingStatus = "cancelled" // Бронь отменена пользователем до оплаты
	BookingStatusFailed    BookingStatus = "failed"    // Оплата не прошла или бронь истекла в момент оплаты
	BookingStatusRefunded  BookingStatus = "refunded"  // Бронь отменена после оплаты, деньги возвращены
)

const DefaultBookingDuration = 10 * time.Minute

// Минимальный и максимальный процент скидки для промокода
const (
	MinPromoDiscountPercent = 5
	MaxPromoDiscountPercent = 15
)

// значение для промо кода в случае отказа
const PromoCodeDenied = "DENIED"

type Booking struct {
	ID              BookingID
	UserID          UserID
	EventID         EventID
	Seats           []Seat
	Status          BookingStatus
	TotalPrice      Money
	ExpiresAt       time.Time
	PromoCode       string // Код промо, если применён
	DiscountPercent int    // Процент скидки (0 если не применён)
	CreatedAt       time.Time
}

func NewBookingID() BookingID {
	return BookingID(uuid.New())
}

// NewBooking создаёт новое бронирование с активным холдом на набор мест.
//
// now передаётся явно, чтобы срок холда был детерминирован в тестах
// (включая граничные случаи с ExpiresAt).
//
// Валидация набора:
//   - список не должен быть пустым;
//   - места не должны повторяться внутри набора;
//   - каждое место должно иметь статус SeatStatusFree;
//   - каждое место должно принадлежать указанному eventID;
//   - цена каждого места должна быть положительной.
//
// Переданный срез мест копируется, чтобы внешние мутации не влияли на бронь.
// TotalPrice вычисляется как сумма цен всех мест и не принимается снаружи.
// При любом нарушении возвращается ошибка, бронь не создаётся.
func NewBooking(userID UserID, eventID EventID, seats []Seat, now time.Time) (*Booking, error) {
	if len(seats) == 0 {
		return nil, fmt.Errorf("%w: не определены места", ErrBookingCannotBeCreated)
	}

	seen := make(map[SeatID]struct{}, len(seats)) // во избежание дублирования мест
	seatsCopy := make([]Seat, len(seats))         // копируем срез для изоляции от вызывающего кода
	var total Money

	for i, s := range seats {
		if _, ok := seen[s.ID]; ok {
			return nil, fmt.Errorf("%w: места повторяются", ErrBookingCannotBeCreated)
		}
		seen[s.ID] = struct{}{}

		if s.Status != SeatStatusFree {
			return nil, fmt.Errorf("%w: место уже занято", ErrBookingCannotBeCreated)
		}

		// Сверяем мероприятие
		if s.EventID != eventID {
			return nil, fmt.Errorf("%w: место не относится к мероприятию", ErrBookingCannotBeCreated)
		}

		// Проверяем положительность цены
		if s.Price <= 0 {
			return nil, fmt.Errorf("%w: для места указана отрицательная цена", ErrBookingCannotBeCreated)
		}

		total += s.Price
		seatsCopy[i] = s
	}

	return &Booking{
		ID:         NewBookingID(),
		UserID:     userID,
		EventID:    eventID,
		Seats:      seatsCopy,
		Status:     BookingStatusPending,
		TotalPrice: total,
		ExpiresAt:  now.Add(DefaultBookingDuration),
		CreatedAt:  now,
	}, nil
}

// RandomGenerator — интерфейс для генерации случайных чисел.
// Нужен для детерминированного тестирования логики промокодов.
type RandomGenerator interface {
	// Intn возвращает случайное число в диапазоне [0, n)
	Intn(n int) int
	// Float64 возвращает случайное число в диапазоне [0.0, 1.0)
	Float64() float64
}

// ApplyPromoCode применяет промокод к брони.
//
// Логика:
//   - Промокод можно применить только один раз к брони в статусе Pending
//   - Возможность применения и размер скидки (5-15%) определяются случайно
//   - Если промокод не может быть применён (случайность), возвращается ошибка
//   - После применения TotalPrice уменьшается на процент скидки
//
// Параметр random инжектится для возможности детерминированного тестирования.
func (b *Booking) ApplyPromoCode(code string, random RandomGenerator) error {
	// проверяем, что промокод не пустой
	if code == "" {
		return fmt.Errorf("%w: пустой промо код", ErrBookingApplyPromo)
	}
	// Проверяем, что промокод ещё не применён
	if b.PromoCode != "" {
		return fmt.Errorf("%w: для этой брони промо код уже был применён", ErrBookingApplyPromo)
	}

	// Промокод можно применить только к активной брони
	if b.Status != BookingStatusPending {
		return fmt.Errorf("%w: промо код можно применить только пока бронь активна", ErrBookingApplyPromo)
	}

	// Случайное определение возможности применения промокода
	// 50% шанс, что промокод будет применён
	if random.Float64() >= 0.5 {
		b.PromoCode = PromoCodeDenied
		return fmt.Errorf("%w: в промо коде отказано", ErrBookingApplyPromo)
	}

	// Генерируем случайный процент скидки
	discountRange := MaxPromoDiscountPercent - MinPromoDiscountPercent + 1
	discountPercent := MinPromoDiscountPercent + random.Intn(discountRange)

	// Применяем промокод
	b.PromoCode = code
	b.DiscountPercent = discountPercent

	// Пересчитываем TotalPrice с учётом скидки
	// TotalPrice = TotalPrice * (100 - discountPercent) / 100
	discountMultiplier := Money(100 - discountPercent)
	b.TotalPrice = b.TotalPrice * discountMultiplier / 100

	return nil
}

// Оплатить бронь.
// Граничный сюжет: момент ExpiresAt уже считается истёкшим, оплата в этот момент возвращает ошибку.
func (b *Booking) Pay(now time.Time) error {
	if b.Status != BookingStatusPending {
		return fmt.Errorf("%w: бронь не активна", ErrBookingPay)
	}
	if !now.Before(b.ExpiresAt) {
		return ErrBookingExpired
	}
	b.Status = BookingStatusPaid
	return nil
}

// Cancel отменяет неоплаченную бронь
func (b *Booking) Cancel() error {
	if b.Status != BookingStatusPending {
		return fmt.Errorf("%w: бронь не активна", ErrBookingCancel)
	}
	b.Status = BookingStatusCancelled
	return nil
}

// ConfirmRefund фиксирует подтверждение возврата денег платёжным шлюзом.
//
// Изменять статус брони, билетов и освобождать места можно только после ответа
// шлюза, поэтому сценарий запроса возврата эту функцию не вызывает.
//
// Допустимые исходные статусы:
//   - paid — возврат по инициативе клиента;
//   - failed — оплата пришла после истечения холда.
//
// Повторное подтверждение возвращает ErrBookingRefundAlreadyConfirmed,
// не меняя состояние брони.
func (b *Booking) ConfirmRefund() error {
	switch b.Status {
	case BookingStatusRefunded:
		return fmt.Errorf("%w: повторное подтверждение возврата", ErrBookingRefundAlreadyConfirmed)
	case BookingStatusPaid, BookingStatusFailed:
		b.Status = BookingStatusRefunded
		return nil
	default:
		return fmt.Errorf("%w: статус %s", ErrBookingNotRefundable, b.Status)
	}
}

// MarkAsFailed переводит заказ в статус неудачного (например, при истечении холда во время оплаты)
func (b *Booking) MarkAsFailed() {
	b.Status = BookingStatusFailed
}

// IsExpired проверяет, истёк ли срок холда для неоплаченного заказа.
// Момент ExpiresAt уже считается истёкшим.
func (b *Booking) IsExpired(now time.Time) bool {
	return b.Status == BookingStatusPending && !now.Before(b.ExpiresAt)
}

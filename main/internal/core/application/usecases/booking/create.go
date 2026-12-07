package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// DefaultMaxActiveBookings — значение N из требования о лимите активных холдов.
// Вынесено в константу, чтобы при появлении конфигурации заменить её на параметр.
const DefaultMaxActiveBookings = 3

var (
	ErrActiveBookingsLimitExceeded = errors.New("превышен лимит активных броней")
	ErrEventNotAvailable           = errors.New("мероприятие недоступно для бронирования")
)

// CreateInput — входные данные сценария бронирования.
//
// SeatIDs — места, выбранные клиентом. Полные данные о местах (цена, событие,
// статус) загружаются из агрегата Event, а не принимаются от клиента.
//
// Now передаётся явно для детерминированности холда в тестах. Если поле не
// заполнено, используется текущее время.
type CreateInput struct {
	UserID  model.UserID
	EventID model.EventID
	SeatIDs []model.SeatID
	Now     time.Time
}

// CreatedPayload — payload outbox-события booking.created.
type CreatedPayload struct {
	BookingID  string              `json:"booking_id"`
	UserID     string              `json:"user_id"`
	EventID    string              `json:"event_id"`
	SeatIDs    []string            `json:"seat_ids"`
	TotalPrice model.Money         `json:"total_price"`
	Status     model.BookingStatus `json:"status"`
	ExpiresAt  time.Time           `json:"expires_at"`
	CreatedAt  time.Time           `json:"created_at"`
}

// CreateUseCase создаёт бронь на набор мест.
//
// Атомарность проверки и захвата мест обеспечивает BookingRepository.CreateWithOutbox:
// usecase лишь собирает доменную бронь и outbox-событие, а адаптер в одной
// транзакции проверяет свободность мест, захолдирует их и сохраняет бронь.
type CreateUseCase struct {
	bookingRepo       ports.BookingRepository
	eventRepo         ports.EventRepository
	userRepo          ports.UserRepository
	maxActiveBookings int
}

func NewCreateUseCase(
	br ports.BookingRepository,
	er ports.EventRepository,
	ur ports.UserRepository,
) *CreateUseCase {
	return &CreateUseCase{
		bookingRepo:       br,
		eventRepo:         er,
		userRepo:          ur,
		maxActiveBookings: DefaultMaxActiveBookings,
	}
}

// NewCreateUseCaseWithLimit позволяет задать лимит активных броней
// из конфигурации. Значение <= 0 отключает проверку лимита.
func NewCreateUseCaseWithLimit(
	br ports.BookingRepository,
	er ports.EventRepository,
	ur ports.UserRepository,
	maxActiveBookings int,
) *CreateUseCase {
	uc := NewCreateUseCase(br, er, ur)
	uc.maxActiveBookings = maxActiveBookings
	return uc
}

// Execute создаёт бронь на выбранные места мероприятия.
func (uc *CreateUseCase) Execute(ctx context.Context, in CreateInput) (*model.Booking, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	if err := validateSeatIDs(in.SeatIDs); err != nil {
		return nil, err
	}

	if err := uc.checkClientRole(ctx, in.UserID); err != nil {
		return nil, err
	}

	if err := uc.checkActiveBookingsLimit(ctx, in.UserID); err != nil {
		return nil, err
	}

	event, err := uc.getBookableEvent(ctx, in.EventID, now)
	if err != nil {
		return nil, err
	}

	seats, err := uc.resolveSeats(event, in.SeatIDs)
	if err != nil {
		return nil, err
	}

	booking, err := model.NewBooking(in.UserID, in.EventID, seats, now)
	if err != nil {
		return nil, err
	}

	return uc.saveBooking(ctx, booking, now)
}

func validateSeatIDs(seatIDs []model.SeatID) error {
	if len(seatIDs) == 0 {
		return fmt.Errorf("%w: не выбраны места", model.ErrBookingCannotBeCreated)
	}
	return nil
}

// checkClientRole проверяет, что пользователь существует и является клиентом.
func (uc *CreateUseCase) checkClientRole(ctx context.Context, userID model.UserID) error {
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

// checkActiveBookingsLimit проверяет лимит неоплаченных броней пользователя.
func (uc *CreateUseCase) checkActiveBookingsLimit(ctx context.Context, userID model.UserID) error {
	if uc.maxActiveBookings <= 0 {
		return nil
	}

	activeCount, err := uc.bookingRepo.CountActiveByUser(ctx, userID)
	if err != nil {
		return err
	}
	if activeCount >= uc.maxActiveBookings {
		return fmt.Errorf(
			"%w: у пользователя %d активных броней, максимум %d",
			ErrActiveBookingsLimitExceeded, activeCount, uc.maxActiveBookings,
		)
	}
	return nil
}

// getBookableEvent загружает мероприятие и проверяет, что на него можно бронировать места.
func (uc *CreateUseCase) getBookableEvent(
	ctx context.Context,
	eventID model.EventID,
	now time.Time,
) (*model.Event, error) {
	event, err := uc.eventRepo.GetByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, model.ErrNotFound
	}

	// Отменённое мероприятие скрываем так же, как в клиентском сценарии просмотра.
	if event.Status == model.EventStatusCancelled {
		return nil, model.ErrNotFound
	}
	if event.Status == model.EventStatusCompleted {
		return nil, fmt.Errorf("%w: мероприятие завершено", ErrEventNotAvailable)
	}
	if !event.StartTime.IsZero() && !now.Before(event.StartTime) {
		return nil, fmt.Errorf("%w: мероприятие уже началось", model.ErrEventAlreadyStarted)
	}
	return event, nil
}

// resolveSeats получает места мероприятия по запрошенным идентификаторам.
func (uc *CreateUseCase) resolveSeats(
	event *model.Event,
	seatIDs []model.SeatID,
) ([]model.Seat, error) {
	return event.SeatsByIDs(seatIDs)
}

// saveBooking сохраняет бронь вместе с outbox-событием в одной транзакции.
func (uc *CreateUseCase) saveBooking(
	ctx context.Context,
	booking *model.Booking,
	now time.Time,
) (*model.Booking, error) {
	payload, err := json.Marshal(CreatedPayload{
		BookingID:  uuid.UUID(booking.ID).String(),
		UserID:     uuid.UUID(booking.UserID).String(),
		EventID:    uuid.UUID(booking.EventID).String(),
		SeatIDs:    seatIDsToStrings(booking.Seats),
		TotalPrice: booking.TotalPrice,
		Status:     booking.Status,
		ExpiresAt:  booking.ExpiresAt,
		CreatedAt:  booking.CreatedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("сериализация payload booking.created: %w", err)
	}

	outbox := ports.NewOutboxAt(ports.OutboxBookingCreated, payload, now)

	if err := uc.bookingRepo.CreateWithOutbox(ctx, booking, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

func seatIDsToStrings(seats []model.Seat) []string {
	ids := make([]string, len(seats))
	for i, seat := range seats {
		ids[i] = uuid.UUID(seat.ID).String()
	}
	return ids
}

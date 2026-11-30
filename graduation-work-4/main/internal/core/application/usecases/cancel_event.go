package usecases

import (
	"context"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type CancelEventInput struct {
	OwnerID domainModel.UserID
	EventID domainModel.EventID
}

type CancelEventUseCase struct {
	eventRepo   ports.EventRepository
	bookingRepo ports.BookingRepository
	seatRepo    ports.SeatRepository
	userRepo    ports.UserRepository
}

func NewCancelEventUseCase(
	er ports.EventRepository,
	br ports.BookingRepository,
	sr ports.SeatRepository,
	ur ports.UserRepository,
) *CancelEventUseCase {
	return &CancelEventUseCase{
		eventRepo:   er,
		bookingRepo: br,
		seatRepo:    sr,
		userRepo:    ur,
	}
}

func (uc *CancelEventUseCase) Execute(ctx context.Context, in CancelEventInput) error {
	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return err
	}
	if user.Role != domainModel.RoleOwner {
		return domainModel.ErrForbidden
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return err
	}
	if event.OwnerID != in.OwnerID {
		return domainModel.ErrForbidden
	}

	if err := event.Cancel(); err != nil {
		return err
	}

	// 1. Отменяем все неоплаченные брони.
	pendingBookings, err := uc.bookingRepo.GetByEventAndStatus(ctx, in.EventID, domainModel.BookingStatusPending)
	if err != nil {
		return err
	}
	for _, b := range pendingBookings {
		_ = b.Cancel()
		outbox := ports.NewOutbox(ports.OutboxEventCancelled, nil) // здесь надо payload продумать
		if err := uc.bookingRepo.UpdateWithOutbox(ctx, b, outbox); err != nil {
			return err
		}
	}

	// 2. Освобождаем все забронированные места мероприятия.
	if err := uc.seatRepo.ReleaseAllByEvent(ctx, in.EventID); err != nil {
		return err
	}

	// 3. Сохраняем отменённое мероприятие.
	if err := uc.eventRepo.Save(ctx, event); err != nil {
		return err
	}

	// 4. Оплаченные брони остаются в статусе paid — инициируем возврат через платёжный шлюз.
	// Это делает отдельный use-case / outbox-событие EventCancelled, чтобы не тянуть gateway сюда.
	// Ниже — псевдо-публикация доменного события через outbox.
	// (Конкретный механизм outbox — задача инфраструктуры.)

	return nil
}

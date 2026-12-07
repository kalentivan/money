package event

import (
	"context"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type GetForCustomerInput struct {
	CustomerID model.UserID
	EventID    model.EventID
}

type GetForCustomerUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewGetForCustomerUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *GetForCustomerUseCase {
	return &GetForCustomerUseCase{
		eventRepo: er,
		userRepo:  ur,
	}
}

func (uc *GetForCustomerUseCase) Execute(ctx context.Context, in GetForCustomerInput) (*model.Event, error) {
	// Пользователь должен существовать (учётная запись), но роль — любая.
	if _, err := uc.userRepo.GetByID(ctx, in.CustomerID); err != nil {
		return nil, err
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	// Отменённые мероприятия скрываем от клиента.
	if event.Status == model.EventStatusCancelled {
		return nil, model.ErrNotFound
	}
	return event, nil
}

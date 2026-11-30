package usecases

import (
	"context"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type GetEventForCustomerInput struct {
	CustomerID domainModel.UserID
	EventID    domainModel.EventID
}

type GetEventForCustomerUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewGetEventForCustomerUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *GetEventForCustomerUseCase {
	return &GetEventForCustomerUseCase{
		eventRepo: er,
		userRepo:  ur,
	}
}

func (uc *GetEventForCustomerUseCase) Execute(ctx context.Context, in GetEventForCustomerInput) (*domainModel.Event, error) {
	// Пользователь должен существовать (учётная запись), но роль — любая.
	if _, err := uc.userRepo.GetByID(ctx, in.CustomerID); err != nil {
		return nil, err
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	// Отменённые мероприятия скрываем от клиента.
	if event.Status == domainModel.EventStatusCancelled {
		return nil, domainModel.ErrNotFound
	}
	return event, nil
}

package usecases

import (
	"context"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type GetEventForOwnerInput struct {
	OwnerID domainModel.UserID
	EventID domainModel.EventID
}

type GetEventForOwnerUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewGetEventForOwnerUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *GetEventForOwnerUseCase {
	return &GetEventForOwnerUseCase{eventRepo: er, userRepo: ur}
}

func (uc *GetEventForOwnerUseCase) Execute(ctx context.Context, in GetEventForOwnerInput) (*domainModel.Event, error) {
	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return nil, err
	}
	if user.Role != domainModel.RoleOwner {
		return nil, domainModel.ErrForbidden
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	if event.OwnerID != in.OwnerID {
		// Не раскрываем факт существования чужого мероприятия.
		return nil, domainModel.ErrNotFound
	}
	return event, nil
}

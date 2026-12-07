package event

import (
	"context"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type GetForOwnerInput struct {
	OwnerID model.UserID
	EventID model.EventID
}

type GetForOwnerUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewGetForOwnerUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *GetForOwnerUseCase {
	return &GetForOwnerUseCase{eventRepo: er, userRepo: ur}
}

func (uc *GetForOwnerUseCase) Execute(ctx context.Context, in GetForOwnerInput) (*model.Event, error) {
	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return nil, err
	}
	if user.Role != model.RoleOwner {
		return nil, model.ErrForbidden
	}

	event, err := uc.eventRepo.GetByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	if event.OwnerID != in.OwnerID {
		// Не раскрываем факт существования чужого мероприятия.
		return nil, model.ErrNotFound
	}
	return event, nil
}

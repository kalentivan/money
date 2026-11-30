package usecases

import (
	"context"
	"time"

	domainModel "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type CreateEventInput struct {
	OwnerID     domainModel.UserID
	Title       string
	Description string
	StartTime   time.Time
	Duration    time.Duration
	Capacity    int
	BasePrice   domainModel.Money
}

type CreateEventUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewCreateEventUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *CreateEventUseCase {
	return &CreateEventUseCase{eventRepo: er, userRepo: ur}
}

func (uc *CreateEventUseCase) Execute(ctx context.Context, in CreateEventInput) (domainModel.EventID, error) {
	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return domainModel.EventID{}, err
	}
	if user.Role != domainModel.RoleOwner {
		return domainModel.EventID{}, domainModel.ErrForbidden
	}

	event, err := domainModel.NewEvent(
		in.OwnerID,
		in.Capacity,
		in.Title,
		in.Description,
		in.StartTime,
		in.Duration,
		in.BasePrice,
	)
	if err != nil {
		return domainModel.EventID{}, err
	}

	if err := uc.eventRepo.CreateWithOverlapCheck(ctx, event); err != nil {
		return domainModel.EventID{}, err
	}
	return event.ID, nil
}

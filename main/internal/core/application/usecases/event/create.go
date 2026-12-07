package event

import (
	"context"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type CreateInput struct {
	OwnerID     model.UserID
	Title       string
	Description string
	StartTime   time.Time
	Duration    time.Duration
	Capacity    int
	BasePrice   model.Money

	// Now передаётся явно для детерминированности расчёта времени в тестах.
	// Если поле не заполнено, используется текущее время.
	Now time.Time
}

type CreateUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewCreateUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *CreateUseCase {
	return &CreateUseCase{eventRepo: er, userRepo: ur}
}

func (uc *CreateUseCase) Execute(ctx context.Context, in CreateInput) (model.EventID, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	user, err := uc.userRepo.GetByID(ctx, in.OwnerID)
	if err != nil {
		return model.EventID{}, err
	}
	if user.Role != model.RoleOwner {
		return model.EventID{}, model.ErrForbidden
	}

	event, err := model.NewEvent(
		in.OwnerID,
		in.Capacity,
		in.Title,
		in.Description,
		now,
		in.StartTime,
		in.Duration,
		in.BasePrice,
	)
	if err != nil {
		return model.EventID{}, err
	}

	if err := uc.eventRepo.CreateWithOverlapCheck(ctx, event); err != nil {
		return model.EventID{}, err
	}
	return event.ID, nil
}

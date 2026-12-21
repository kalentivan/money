package event

import (
	"context"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

const (
	// DefaultAfishaLimit — размер страницы афиши, если он не задан вызывающим.
	DefaultAfishaLimit = 20
	// MaxAfishaLimit — максимальный размер страницы афиши.
	MaxAfishaLimit = 100
)

type GetAfishaInput struct {
	UserID model.UserID

	// Now передаётся явно для детерминированности в тестах; нулевое значение
	// заменяется на текущее время.
	Now time.Time
	// Limit и Offset задают страницу; некорректные значения нормализуются.
	Limit  int
	Offset int
}

type GetAfishaResult struct {
	Events []*model.Event
	Total  int
	Limit  int
	Offset int
}

type GetAfishaUseCase struct {
	eventRepo ports.EventRepository
	userRepo  ports.UserRepository
}

func NewGetAfishaUseCase(
	er ports.EventRepository,
	ur ports.UserRepository,
) *GetAfishaUseCase {
	return &GetAfishaUseCase{eventRepo: er, userRepo: ur}
}

func (uc *GetAfishaUseCase) Execute(ctx context.Context, in GetAfishaInput) (*GetAfishaResult, error) {
	// Афиша доступна любой роли, но пользователь должен существовать.
	if _, err := uc.userRepo.GetByID(ctx, in.UserID); err != nil {
		return nil, err
	}

	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	limit := in.Limit
	if limit <= 0 {
		limit = DefaultAfishaLimit
	}
	if limit > MaxAfishaLimit {
		limit = MaxAfishaLimit
	}
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}

	events, total, err := uc.eventRepo.GetActiveAfter(ctx, now, limit, offset)
	if err != nil {
		return nil, err
	}

	// Репозиторий уже фильтрует planned и starts_at > now; оставляем проверку
	// здесь, чтобы usecase был корректным с любой реализацией порта.
	visible := make([]*model.Event, 0, len(events))
	for _, event := range events {
		if event == nil || event.Status != model.EventStatusPlanned || event.IsStarted(now) {
			continue
		}
		visible = append(visible, event)
	}

	return &GetAfishaResult{
		Events: visible,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}, nil
}

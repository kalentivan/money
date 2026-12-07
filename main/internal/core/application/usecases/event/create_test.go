package event

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func validCreateInput(ownerID model.UserID) CreateInput {
	return CreateInput{
		OwnerID:     ownerID,
		Title:       "Концерт",
		Description: "Описание",
		StartTime:   testNow.Add(2 * time.Hour),
		Duration:    90 * time.Minute,
		Capacity:    10,
		BasePrice:   1000,
		Now:         testNow,
	}
}

func TestCreateEvent_Execute_Success(t *testing.T) {
	ownerID := model.NewUserID()
	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{}
	uc := NewCreateUseCase(eventRepo, userRepo)

	in := validCreateInput(ownerID)
	id, err := uc.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id == (model.EventID{}) {
		t.Fatal("expected non-zero event id")
	}
	if userRepo.calls != 1 {
		t.Fatalf("expected 1 user repo call, got %d", userRepo.calls)
	}
	if eventRepo.createCalls != 1 {
		t.Fatalf("expected 1 CreateWithOverlapCheck call, got %d", eventRepo.createCalls)
	}

	created := eventRepo.created
	if created == nil {
		t.Fatal("repository did not receive the event")
	}
	if created.ID != id {
		t.Fatalf("returned id %v does not match created event %v", id, created.ID)
	}
	if created.OwnerID != ownerID {
		t.Fatalf("unexpected owner: %v", created.OwnerID)
	}
	if created.Status != model.EventStatusPlanned {
		t.Fatalf("unexpected status: %s", created.Status)
	}
	if created.Capacity != in.Capacity || len(created.Seats) != in.Capacity {
		t.Fatalf("unexpected capacity/seats: %d/%d", created.Capacity, len(created.Seats))
	}
	if !created.StartTime.Equal(in.StartTime) {
		t.Fatalf("unexpected start time: %v", created.StartTime)
	}
	if created.Duration != in.Duration {
		t.Fatalf("unexpected duration: %v", created.Duration)
	}
	if created.Title != in.Title || created.Description != in.Description {
		t.Fatalf("unexpected title/description: %q/%q", created.Title, created.Description)
	}
}

func TestCreateEvent_Execute_DefaultNow(t *testing.T) {
	ownerID := model.NewUserID()
	userRepo := &fakeUserRepo{user: &model.User{ID: ownerID, Role: model.RoleOwner}}
	eventRepo := &fakeEventRepo{}
	uc := NewCreateUseCase(eventRepo, userRepo)

	in := validCreateInput(ownerID)
	in.Now = time.Time{}
	in.StartTime = time.Now().Add(2 * time.Hour)

	if _, err := uc.Execute(context.Background(), in); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if eventRepo.createCalls != 1 {
		t.Fatalf("expected 1 CreateWithOverlapCheck call, got %d", eventRepo.createCalls)
	}
}

func TestCreateEvent_Execute_Validation(t *testing.T) {
	ownerID := model.NewUserID()

	tests := []struct {
		name       string
		user       *model.User
		userErr    error
		mutate     func(*CreateInput)
		createErr  error
		wantErr    error
		wantCreate int
	}{
		{
			name:    "пользователь не найден",
			userErr: model.ErrNotFound,
			wantErr: model.ErrNotFound,
		},
		{
			name:    "ошибка загрузки пользователя",
			userErr: errors.New("db error"),
			wantErr: errors.New("db error"),
		},
		{
			name:    "роль клиента запрещена",
			user:    &model.User{ID: ownerID, Role: model.RoleClient},
			wantErr: model.ErrForbidden,
		},
		{
			name:    "роль контролёра запрещена",
			user:    &model.User{ID: ownerID, Role: model.RoleController},
			wantErr: model.ErrForbidden,
		},
		{
			name: "старт раньше минимального времени организации",
			mutate: func(in *CreateInput) {
				in.StartTime = testNow.Add(domain.MinOrganizationTime - time.Minute)
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "старт в прошлом",
			mutate: func(in *CreateInput) {
				in.StartTime = testNow.Add(-time.Hour)
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "старт ровно на границе допустим",
			mutate: func(in *CreateInput) {
				in.StartTime = testNow.Add(domain.MinOrganizationTime)
			},
			wantCreate: 1,
		},
		{
			name: "нулевая длительность",
			mutate: func(in *CreateInput) {
				in.Duration = 0
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "отрицательная длительность",
			mutate: func(in *CreateInput) {
				in.Duration = -time.Hour
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "нулевая вместимость",
			mutate: func(in *CreateInput) {
				in.Capacity = 0
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "отрицательная вместимость",
			mutate: func(in *CreateInput) {
				in.Capacity = -1
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "вместимость больше максимума",
			mutate: func(in *CreateInput) {
				in.Capacity = domain.MaxEventCapacity + 1
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "нулевая цена",
			mutate: func(in *CreateInput) {
				in.BasePrice = 0
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name: "отрицательная цена",
			mutate: func(in *CreateInput) {
				in.BasePrice = -1
			},
			wantErr: model.ErrEventCannotBeCreated,
		},
		{
			name:      "пересечение с другим мероприятием",
			createErr: model.ErrEventOverlaps,
			wantErr:   model.ErrEventOverlaps,
			// NewEvent прошёл валидацию, значит попытка создания была.
			wantCreate: 1,
		},
		{
			name:       "ошибка репозитория при создании",
			createErr:  errors.New("db error"),
			wantErr:    errors.New("db error"),
			wantCreate: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validCreateInput(ownerID)
			if tc.mutate != nil {
				tc.mutate(&in)
			}

			user := tc.user
			if user == nil && tc.userErr == nil {
				user = &model.User{ID: ownerID, Role: model.RoleOwner}
			}

			userRepo := &fakeUserRepo{user: user, err: tc.userErr}
			eventRepo := &fakeEventRepo{createErr: tc.createErr}
			uc := NewCreateUseCase(eventRepo, userRepo)

			id, err := uc.Execute(context.Background(), in)
			wantError(t, err, tc.wantErr)

			if eventRepo.createCalls != tc.wantCreate {
				t.Fatalf("expected %d CreateWithOverlapCheck calls, got %d", tc.wantCreate, eventRepo.createCalls)
			}
			if tc.wantCreate == 0 && eventRepo.created != nil {
				t.Fatal("event must not be created on validation failure")
			}
			if err != nil && id != (model.EventID{}) {
				t.Fatalf("expected zero event id on error, got %v", id)
			}
		})
	}
}

package event

import (
	"context"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func TestGetEventForCustomer_Execute(t *testing.T) {
	tests := []struct {
		name           string
		user           *model.User
		userErr        error
		event          *model.Event
		eventErr       error
		wantErr        error
		wantEvent      bool
		wantEventCalls int
	}{
		{
			name:           "клиент видит запланированное мероприятие",
			user:           &model.User{Role: model.RoleClient},
			event:          newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:           "организатор видит мероприятие",
			user:           &model.User{Role: model.RoleOwner},
			event:          newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:           "контролёр видит мероприятие",
			user:           &model.User{Role: model.RoleController},
			event:          newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:           "прошедшее мероприятие видно клиенту",
			user:           &model.User{Role: model.RoleClient},
			event:          newEvent(model.EventStatusCompleted, testNow.Add(-24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:    "пользователь не найден",
			userErr: model.ErrNotFound,
			wantErr: model.ErrNotFound,
		},
		{
			name:    "ошибка загрузки пользователя",
			userErr: errNotImplemented,
			wantErr: errNotImplemented,
		},
		{
			name:           "мероприятие не найдено",
			user:           &model.User{Role: model.RoleClient},
			eventErr:       model.ErrNotFound,
			wantErr:        model.ErrNotFound,
			wantEventCalls: 1,
		},
		{
			name:           "отменённое мероприятие скрыто",
			user:           &model.User{Role: model.RoleClient},
			event:          newEvent(model.EventStatusCancelled, testNow.Add(24*time.Hour)),
			wantErr:        model.ErrNotFound,
			wantEventCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userID := model.NewUserID()
			user := tc.user
			if user != nil {
				user.ID = userID
			}

			event := tc.event
			if event == nil && tc.eventErr == nil {
				event = newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour))
			}

			userRepo := &fakeUserRepo{user: user, err: tc.userErr}
			eventRepo := &fakeEventRepo{event: event, getErr: tc.eventErr}
			uc := NewGetForCustomerUseCase(eventRepo, userRepo)

			eventID := model.NewEventID()
			if event != nil {
				eventID = event.ID
			}

			got, err := uc.Execute(context.Background(), GetForCustomerInput{
				CustomerID: userID,
				EventID:    eventID,
			})

			wantError(t, err, tc.wantErr)
			if got == nil && tc.wantEvent {
				t.Fatal("expected event, got nil")
			}
			if tc.wantEvent && got != event {
				t.Fatal("expected the same event instance")
			}
			if !tc.wantEvent && got != nil {
				t.Fatalf("expected nil event, got %+v", got)
			}
			if eventRepo.getCalls != tc.wantEventCalls {
				t.Fatalf("expected %d GetByID calls, got %d", tc.wantEventCalls, eventRepo.getCalls)
			}
		})
	}
}

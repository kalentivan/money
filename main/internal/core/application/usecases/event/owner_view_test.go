package event

import (
	"context"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func TestGetEventForOwner_Execute(t *testing.T) {
	tests := []struct {
		name           string
		user           *model.User
		userErr        error
		event          *model.Event
		eventErr       error
		foreignOwner   bool
		wantErr        error
		wantEvent      bool
		wantEventCalls int
	}{
		{
			name:           "организатор видит своё запланированное мероприятие",
			user:           &model.User{Role: model.RoleOwner},
			event:          newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:           "организатор видит своё отменённое мероприятие",
			user:           &model.User{Role: model.RoleOwner},
			event:          newEvent(model.EventStatusCancelled, testNow.Add(24*time.Hour)),
			wantEvent:      true,
			wantEventCalls: 1,
		},
		{
			name:           "организатор видит своё прошедшее мероприятие",
			user:           &model.User{Role: model.RoleOwner},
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
			name:    "роль клиента запрещена",
			user:    &model.User{Role: model.RoleClient},
			wantErr: model.ErrForbidden,
		},
		{
			name:    "роль контролёра запрещена",
			user:    &model.User{Role: model.RoleController},
			wantErr: model.ErrForbidden,
		},
		{
			name:           "мероприятие не найдено",
			user:           &model.User{Role: model.RoleOwner},
			eventErr:       model.ErrNotFound,
			wantErr:        model.ErrNotFound,
			wantEventCalls: 1,
		},
		{
			name:           "чужое мероприятие не раскрывается",
			user:           &model.User{Role: model.RoleOwner},
			event:          newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour)),
			foreignOwner:   true,
			wantErr:        model.ErrNotFound,
			wantEventCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ownerID := model.NewUserID()
			user := tc.user
			if user != nil {
				user.ID = ownerID
			}

			event := tc.event
			if event == nil && tc.eventErr == nil {
				event = newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour))
			}
			if event != nil {
				if tc.foreignOwner {
					event.OwnerID = model.NewUserID()
				} else {
					event.OwnerID = ownerID
				}
			}

			userRepo := &fakeUserRepo{user: user, err: tc.userErr}
			eventRepo := &fakeEventRepo{event: event, getErr: tc.eventErr}
			uc := NewGetForOwnerUseCase(eventRepo, userRepo)

			eventID := model.NewEventID()
			if event != nil {
				eventID = event.ID
			}

			got, err := uc.Execute(context.Background(), GetForOwnerInput{
				OwnerID: ownerID,
				EventID: eventID,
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

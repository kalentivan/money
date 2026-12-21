package event

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func TestGetAfishaUseCase_Execute(t *testing.T) {
	future := newEvent(model.EventStatusPlanned, testNow.Add(24*time.Hour))
	later := newEvent(model.EventStatusPlanned, testNow.Add(48*time.Hour))

	tests := []struct {
		name           string
		role           model.Role
		userErr        error
		activeEvents   []*model.Event
		activeTotal    int
		activeErr      error
		wantErr        error
		wantEvents     []*model.Event
		wantTotal      int
		wantActiveCall int
	}{
		{
			name:           "клиент видит афишу",
			role:           model.RoleClient,
			activeEvents:   []*model.Event{future, later},
			activeTotal:    2,
			wantEvents:     []*model.Event{future, later},
			wantTotal:      2,
			wantActiveCall: 1,
		},
		{
			name:           "организатор видит афишу",
			role:           model.RoleOwner,
			activeEvents:   []*model.Event{future},
			activeTotal:    1,
			wantEvents:     []*model.Event{future},
			wantTotal:      1,
			wantActiveCall: 1,
		},
		{
			name:           "контролёр видит афишу",
			role:           model.RoleController,
			activeEvents:   []*model.Event{future},
			activeTotal:    1,
			wantEvents:     []*model.Event{future},
			wantTotal:      1,
			wantActiveCall: 1,
		},
		{
			name:           "пустая афиша",
			role:           model.RoleClient,
			activeTotal:    0,
			wantEvents:     []*model.Event{},
			wantTotal:      0,
			wantActiveCall: 1,
		},
		{
			name:           "пользователь не найден",
			role:           model.RoleClient,
			userErr:        model.ErrNotFound,
			wantErr:        model.ErrNotFound,
			wantActiveCall: 0,
		},
		{
			name:           "ошибка репозитория",
			role:           model.RoleClient,
			activeErr:      errors.New("db down"),
			wantErr:        errors.New("db down"),
			wantActiveCall: 1,
		},
		{
			name: "отменённые и начавшиеся скрыты",
			role: model.RoleClient,
			activeEvents: []*model.Event{
				newEvent(model.EventStatusCancelled, testNow.Add(24*time.Hour)),
				newEvent(model.EventStatusPlanned, testNow),
				future,
			},
			activeTotal:    3,
			wantEvents:     []*model.Event{future},
			wantTotal:      3,
			wantActiveCall: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userID := model.NewUserID()
			userRepo := &fakeUserRepo{user: &model.User{ID: userID, Role: tc.role}, err: tc.userErr}
			eventRepo := &fakeEventRepo{
				activeEvents: tc.activeEvents,
				activeTotal:  tc.activeTotal,
				activeErr:    tc.activeErr,
			}
			uc := NewGetAfishaUseCase(eventRepo, userRepo)

			got, err := uc.Execute(context.Background(), GetAfishaInput{
				UserID: userID,
				Now:    testNow,
				Limit:  20,
				Offset: 0,
			})

			wantError(t, err, tc.wantErr)
			if eventRepo.activeCalls != tc.wantActiveCall {
				t.Fatalf("expected %d GetActiveAfter calls, got %d", tc.wantActiveCall, eventRepo.activeCalls)
			}
			if tc.wantErr != nil {
				if got != nil {
					t.Fatalf("expected nil result on error, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected result, got nil")
			}
			if len(got.Events) != len(tc.wantEvents) {
				t.Fatalf("expected %d events, got %d", len(tc.wantEvents), len(got.Events))
			}
			for i := range tc.wantEvents {
				if got.Events[i] != tc.wantEvents[i] {
					t.Fatalf("event[%d]: expected the same instance", i)
				}
			}
			if got.Total != tc.wantTotal {
				t.Fatalf("expected total %d, got %d", tc.wantTotal, got.Total)
			}
			if eventRepo.activeAfter != testNow {
				t.Fatalf("expected now %v, got %v", testNow, eventRepo.activeAfter)
			}
			if eventRepo.activeLimit != 20 || eventRepo.activeOffset != 0 {
				t.Fatalf("expected limit/offset 20/0, got %d/%d", eventRepo.activeLimit, eventRepo.activeOffset)
			}
		})
	}
}

func TestGetAfishaUseCase_Execute_Defaults(t *testing.T) {
	before := time.Now()
	userID := model.NewUserID()
	userRepo := &fakeUserRepo{user: &model.User{ID: userID, Role: model.RoleClient}}
	eventRepo := &fakeEventRepo{}

	got, err := NewGetAfishaUseCase(eventRepo, userRepo).Execute(
		context.Background(),
		GetAfishaInput{UserID: userID, Limit: 101, Offset: -5},
	)
	after := time.Now()

	wantError(t, err, nil)
	if got == nil {
		t.Fatal("expected result, got nil")
	}
	if got.Limit != MaxAfishaLimit {
		t.Fatalf("expected clamped limit %d, got %d", MaxAfishaLimit, got.Limit)
	}
	if got.Offset != 0 {
		t.Fatalf("expected clamped offset 0, got %d", got.Offset)
	}
	if eventRepo.activeAfter.Before(before) || eventRepo.activeAfter.After(after) {
		t.Fatalf("zero Now must be replaced with current time, got %v", eventRepo.activeAfter)
	}
	if eventRepo.activeLimit != MaxAfishaLimit || eventRepo.activeOffset != 0 {
		t.Fatalf("expected repo limit/offset %d/0, got %d/%d",
			MaxAfishaLimit, eventRepo.activeLimit, eventRepo.activeOffset)
	}
}

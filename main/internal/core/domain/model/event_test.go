package domainModel

import (
	"errors"
	"testing"
	"time"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain"
)

func mustEvent(t *testing.T, capacity int) *Event {
	t.Helper()

	ev, err := NewEvent(
		NewUserID(),
		capacity,
		"Test",
		"Event for testing",
		time.Now().Add(time.Hour),
		2*time.Hour,
		Money(5),
	)
	if err != nil {
		t.Fatalf("NewEvent: неожиданная ошибка: %v", err)
	}
	return ev
}

func TestNewEvent_Success(t *testing.T) {
	ownerID := NewUserID()
	start := time.Now().Add(time.Hour)
	price := Money(100)

	ev, err := NewEvent(ownerID, 10, "Концерт", "описание", start, 90*time.Minute, price)
	if err != nil {
		t.Fatalf("ожидали nil ошибку, получили: %v", err)
	}
	if ev == nil {
		t.Fatal("ожидали событие, получили nil")
	}
	if ev.ID == (EventID{}) {
		t.Error("ID не должен быть нулевым")
	}
	if ev.OwnerID != ownerID {
		t.Errorf("OwnerID: got %v, want %v", ev.OwnerID, ownerID)
	}
	if ev.Capacity != 10 {
		t.Errorf("Capacity: got %d, want 10", ev.Capacity)
	}
	if ev.Title != "Концерт" || ev.Description != "описание" {
		t.Errorf("Title/Description не совпадают: %q / %q", ev.Title, ev.Description)
	}
	if !ev.StartTime.Equal(start) {
		t.Errorf("StartTime: got %v, want %v", ev.StartTime, start)
	}
	if ev.Duration != 90*time.Minute {
		t.Errorf("Duration: got %v, want 90m", ev.Duration)
	}
	if ev.Status != EventStatusPlanned {
		t.Errorf("Status: got %s, want %s", ev.Status, EventStatusPlanned)
	}
	if len(ev.Seats) != 10 {
		t.Errorf("len(Seats): got %d, want 10", len(ev.Seats))
	}
}

func TestNewEvent_InvalidCapacity(t *testing.T) {
	start := time.Now().Add(time.Hour)
	cases := []struct {
		name     string
		capacity int
	}{
		{"zero", 0},
		{"negative", -5},
		{"too large", domain.MaxEventCapacity + 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev, err := NewEvent(UserID{}, tc.capacity, "t", "d", start, time.Hour, Money(5))
			if !errors.Is(err, ErrInvalidCapacity) {
				t.Fatalf("ожидали ErrInvalidCapacity, получили: %v", err)
			}
			if ev != nil {
				t.Error("при ошибке событие должно быть nil")
			}
		})
	}
}

func TestNewEvent_MaxCapacityAllowed(t *testing.T) {
	ev, err := NewEvent(UserID{}, domain.MaxEventCapacity, "t", "d",
		time.Now().Add(time.Hour), time.Hour, Money(5))
	if err != nil {
		t.Fatalf("граничное значение должно быть допустимым: %v", err)
	}
	if len(ev.Seats) != domain.MaxEventCapacity {
		t.Errorf("len(Seats): got %d, want %d", len(ev.Seats), domain.MaxEventCapacity)
	}
}

func TestNewEvent_SeatsGeneration(t *testing.T) {
	const capacity = 25 // 3 ряда по 10: 10, 10, 5
	ev := mustEvent(t, capacity)

	if len(ev.Seats) != capacity {
		t.Fatalf("len(Seats): got %d, want %d", len(ev.Seats), capacity)
	}

	// Все места привязаны к событию, свободны и одинаковы по цене
	for i, s := range ev.Seats {
		if s == nil {
			t.Fatalf("seat[%d] == nil", i)
		}
		if s.EventID != ev.ID {
			t.Errorf("seat[%d].EventID: got %v, want %v", i, s.EventID, ev.ID)
		}
		if s.Status != SeatStatusFree {
			t.Errorf("seat[%d].Status: got %s, want %s", i, s.Status, SeatStatusFree)
		}
	}

	// Уникальность ID мест
	ids := make(map[SeatID]struct{}, len(ev.Seats))
	for _, s := range ev.Seats {
		if _, dup := ids[s.ID]; dup {
			t.Errorf("дубликат SeatID: %v", s.ID)
		}
		ids[s.ID] = struct{}{}
	}

	// Проверка раскладки: последний ряд неполный
	lastRow := ev.Seats[len(ev.Seats)-1].Row
	countInLastRow := 0
	for _, s := range ev.Seats {
		if s.Row == lastRow {
			countInLastRow++
		}
	}
	if countInLastRow != capacity-2*domain.DefaultSeatsPerRow {
		t.Errorf("в последнем ряду %d мест, ожидали %d",
			countInLastRow, capacity-2*domain.DefaultSeatsPerRow)
	}
}

func TestFormatRow(t *testing.T) {
	cases := []struct {
		row  int
		want string
	}{
		{1, "A"},
		{2, "B"},
		{26, "Z"},
		{27, "AA"},
		{28, "AB"},
		{52, "AZ"},
		{53, "BA"},
	}
	for _, tc := range cases {
		if got := formatRow(tc.row); got != tc.want {
			t.Errorf("formatRow(%d) = %q, want %q", tc.row, got, tc.want)
		}
	}
}

func TestEvent_EndTime(t *testing.T) {
	start := time.Date(2030, 1, 1, 18, 0, 0, 0, time.UTC)
	ev := &Event{StartTime: start, Duration: 90 * time.Minute}
	want := time.Date(2030, 1, 1, 19, 30, 0, 0, time.UTC)
	if got := ev.EndTime(); !got.Equal(want) {
		t.Errorf("EndTime: got %v, want %v", got, want)
	}
}

func TestEvent_IsStarted(t *testing.T) {
	t.Run("not started yet", func(t *testing.T) {
		ev := &Event{StartTime: time.Now().Add(time.Hour)}
		if ev.IsStarted() {
			t.Error("ожидали false для будущего события")
		}
	})
	t.Run("already started", func(t *testing.T) {
		ev := &Event{StartTime: time.Now().Add(-time.Minute)}
		if !ev.IsStarted() {
			t.Error("ожидали true для прошедшего события")
		}
	})
}

func TestEvent_IsOwnedBy(t *testing.T) {
	ev := mustEvent(t, 10)
	other := NewUserID()

	if !ev.IsOwnedBy(ev.OwnerID) {
		t.Error("владелец должен распознаваться")
	}
	if ev.IsOwnedBy(other) {
		t.Error("чужой не должен распознаваться как владелец")
	}
}

func TestEvent_Cancel(t *testing.T) {
	t.Run("cancel planned event", func(t *testing.T) {
		ev := &Event{
			StartTime: time.Now().Add(time.Hour),
			Status:    EventStatusPlanned,
		}
		if err := ev.Cancel(); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		if ev.Status != EventStatusCancelled {
			t.Errorf("Status: got %s, want %s", ev.Status, EventStatusCancelled)
		}
	})

	t.Run("cancel already cancelled is no-op", func(t *testing.T) {
		ev := &Event{Status: EventStatusCancelled}
		if err := ev.Cancel(); err != nil {
			t.Errorf("повторный Cancel не должен ошибаться: %v", err)
		}
		if ev.Status != EventStatusCancelled {
			t.Errorf("Status изменился: %s", ev.Status)
		}
	})

	t.Run("cancel started event fails", func(t *testing.T) {
		ev := &Event{
			StartTime: time.Now().Add(-time.Minute),
			Status:    EventStatusPlanned,
		}
		err := ev.Cancel()
		if !errors.Is(err, ErrEventAlreadyStarted) {
			t.Fatalf("ожидали ErrEventAlreadyStarted, получили: %v", err)
		}
		if ev.Status != EventStatusPlanned {
			t.Errorf("Status не должен меняться, got %s", ev.Status)
		}
	})
}

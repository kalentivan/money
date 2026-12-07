package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain"
)

var (
	ErrEventCannotBeCreated = errors.New("мероприятие не может быть создано")
	ErrInvalidCapacity      = errors.New("некорректная вместимость мероприятия")
	ErrEventOverlaps        = errors.New("мероприятие пересекается по времени с другим мероприятием")
	ErrEventAlreadyStarted  = errors.New("мероприятие уже началось")
	ErrInvalidValue         = errors.New("некорректное значение")
)

type EventID uuid.UUID

func NewEventID() EventID { return EventID(uuid.New()) }

type EventStatus string

const (
	EventStatusPlanned   EventStatus = "planned"   // запланировано
	EventStatusCancelled EventStatus = "cancelled" // отменено организатором
	EventStatusCompleted EventStatus = "completed" // прошло
)

// Event —  мероприятие.
type Event struct {
	ID          EventID
	Capacity    int    // количество мест
	OwnerID     UserID // идентификатор организатора
	Title       string
	Description string
	StartTime   time.Time
	Duration    time.Duration // длительность
	Seats       []*Seat       // места
	Status      EventStatus
}

// NewEvent создаёт новое мероприятие
func NewEvent(
	ownerID UserID, capacity int, title, description string, now time.Time,
	startTime time.Time, duration time.Duration, basePrice Money) (*Event, error) {
	if startTime.Before(now.Add(domain.MinOrganizationTime)) {
		return nil, fmt.Errorf("%w: мероприятие надо создавать минимум за %v ч", ErrEventCannotBeCreated, domain.MinOrganizationTime.Hours())
	}

	if duration <= 0 {
		return nil, fmt.Errorf("%w: длительность мероприятия должна быть положительной", ErrEventCannotBeCreated)
	}
	if basePrice <= 0 {
		return nil, fmt.Errorf("%w: первоначальная цена на билеты меньше 0", ErrEventCannotBeCreated)
	}
	if capacity <= 0 {
		return nil, fmt.Errorf("%w: запрошено некорректное кол-во мест %d", ErrEventCannotBeCreated, capacity)
	}

	if capacity > domain.MaxEventCapacity {
		return nil, fmt.Errorf("%w: запрошено %d мест, максимум %d",
			ErrEventCannotBeCreated, capacity, domain.MaxEventCapacity)
	}

	eventID := NewEventID()

	seats := generateSeats(eventID, capacity, basePrice)

	event := &Event{
		ID:          eventID,
		Capacity:    capacity,
		OwnerID:     ownerID,
		Title:       title,
		Description: description,
		StartTime:   startTime,
		Duration:    duration,
		Seats:       seats,
		Status:      EventStatusPlanned,
	}

	return event, nil
}

// generateSeats генерирует места по вместимости
func generateSeats(eventID EventID, capacity int, basePrice Money) []*Seat {
	seats := make([]*Seat, 0, capacity)

	rows := (capacity + domain.DefaultSeatsPerRow - 1) / domain.DefaultSeatsPerRow // Округление вверх

	for row := 1; row <= rows; row++ {
		seatsInRow := domain.DefaultSeatsPerRow
		if row == rows {
			seatsInRow = capacity - (rows-1)*domain.DefaultSeatsPerRow // Последний ряд может быть неполным
		}

		for num := 1; num <= seatsInRow; num++ {
			seats = append(seats, &Seat{
				ID:      NewSeatID(),
				EventID: eventID,
				Row:     formatRow(row),
				Number:  formatNumber(num),
				Price:   basePrice,
				Status:  SeatStatusFree,
			})
		}
	}

	return seats
}

func formatRow(row int) string {
	// A, B, C, ... Z, AA, AB, ...
	if row <= 26 {
		return string(rune('A' + row - 1))
	}
	return string(rune('A'+(row-1)/26-1)) + string(rune('A'+(row-1)%26))
}

func formatNumber(num int) string {
	return fmt.Sprintf("%d", num)
}

// IsOwnedBy проверяет принадлежность мероприятия организатору.
func (e *Event) IsOwnedBy(userID UserID) bool { return e.OwnerID == userID }

// EndTime возвращает время окончания мероприятия
func (e *Event) EndTime() time.Time {
	return e.StartTime.Add(e.Duration)
}

// IsStarted возвращает true если мероприятие уже идёт, иначе - false.
// now передаётся явно, чтобы граница старта была детерминирована в тестах.
func (e *Event) IsStarted(now time.Time) bool {
	return !now.Before(e.StartTime)
}

// ReleaseSeats освобождает все места мероприятия.
func (e *Event) ReleaseSeats() {
	for _, seat := range e.Seats {
		seat.Status = SeatStatusFree
		seat.BookedUntil = nil
	}
}

// Cancel отменяет мероприятие.
// now передаётся явно, чтобы граница старта была детерминирована в тестах.
func (e *Event) Cancel(now time.Time) error {
	if e.Status == EventStatusCancelled {
		return nil
	}
	if e.IsStarted(now) {
		return ErrEventAlreadyStarted
	}
	e.Status = EventStatusCancelled
	return nil
}

// SeatsByIDs возвращает копии мест мероприятия в порядке запрошенных идентификаторов.
// Если хотя бы одно место не найдено в мероприятии, возвращает ErrInvalidValue.
func (e *Event) SeatsByIDs(ids []SeatID) ([]Seat, error) {
	// Вместимость мероприятия ограничена MaxEventCapacity, поэтому линейный
	// поиск проще и достаточен: не нужен дополнительный map и его аллокация.
	seats := make([]Seat, 0, len(ids))
	for _, id := range ids {
		var found *Seat
		for _, seat := range e.Seats {
			if seat != nil && seat.ID == id {
				found = seat
				break
			}
		}
		if found == nil {
			return nil, fmt.Errorf("%w: место %s не относится к мероприятию", ErrInvalidValue, uuid.UUID(id))
		}
		seats = append(seats, *found)
	}

	return seats, nil
}

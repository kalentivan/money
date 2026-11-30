package domainModel

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain"
)

var (
	ErrInvalidCapacity     = errors.New("некорректная вместимость мероприятия")
	ErrEventOverlaps       = errors.New("мероприятие пересекается по времени с другим мероприятием")
	ErrEventAlreadyStarted = errors.New("мероприятие уже началось")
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
	ownerID UserID, capacity int, title, description string,
	startTime time.Time, duration time.Duration, basePrice Money) (*Event, error) {
	if capacity <= 0 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidCapacity, capacity)
	}

	if capacity > domain.MaxEventCapacity {
		return nil, fmt.Errorf("%w: запрошено %d мест, максимум %d",
			ErrInvalidCapacity, capacity, domain.MaxEventCapacity)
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

// IsStarted возвращает true если мероприятие уже идёт, иначе - false
func (e *Event) IsStarted() bool {
	return !time.Now().Before(e.StartTime)
}

// Cancel отменяет мероприятие
func (e *Event) Cancel() error {
	if e.Status == EventStatusCancelled {
		return nil
	}
	if e.IsStarted() {
		return ErrEventAlreadyStarted
	}
	e.Status = EventStatusCancelled
	return nil
}

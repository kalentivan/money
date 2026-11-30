package domainModel

import (
	"github.com/google/uuid"
	"time"
)

type SeatID uuid.UUID

func NewSeatID() SeatID { return SeatID(uuid.New()) }

type SeatStatus string

const (
	SeatStatusFree   SeatStatus = "free"   // свободно
	SeatStatusBooked SeatStatus = "booked" // забронировано
	SeatStatusOccupy SeatStatus = "occupy" // занято
)

type Money int64

type Seat struct {
	ID          SeatID
	EventID     EventID
	Row         string
	Number      string
	Price       Money
	Status      SeatStatus
	BookedUntil *time.Time // до какого времени место забронировано
}

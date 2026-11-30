package ports

import (
	"time"
	"uuid"
)

type OutboxID uuid.UUID

func NewOutboxID() OutboxID { return OutboxID(uuid.New()) }

type OutboxType string

const (
	OutboxEventCancelled OutboxType = "event.cancelled" // запланировано
)

// OutboxEvent представляет событие для transactional outbox
type Outbox struct {
	ID        OutboxID
	EventType OutboxType // например, "booking.created", "booking.paid", "booking.expired"
	Payload   []byte
	CreatedAt time.Time
}

// NewOutboxEvent создаёт новое событие outbox.
// created_at проставляется автоматически (time.Now().UTC()), payload копируется,
// чтобы избежать алиасинга с вызывающим кодом.
func NewOutbox(eventType OutboxType, payload []byte) *Outbox {
	var p []byte
	if payload != nil {
		p = make([]byte, len(payload))
		copy(p, payload)
	}

	return &Outbox{
		ID:        NewOutboxID(),
		EventType: eventType,
		Payload:   p,
		CreatedAt: time.Now().UTC(),
	}
}

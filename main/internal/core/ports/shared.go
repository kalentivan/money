package ports

import (
	"github.com/google/uuid"
	"time"
)

type OutboxID uuid.UUID

func NewOutboxID() OutboxID { return OutboxID(uuid.New()) }

type OutboxType string

const (
	OutboxEventCancelled         OutboxType = "event.cancelled"          // запланировано
	OutboxBookingCreated         OutboxType = "booking.created"          // бронь создана, места захолдированы
	OutboxBookingCancelled       OutboxType = "booking.cancelled"        // бронь отменена клиентом, места освобождены
	OutboxBookingPayRequest      OutboxType = "booking.pay.request"      // заявка на оплату брони отправлена платёжному сервису
	OutboxBookingPayConfirmed    OutboxType = "booking.pay.confirmed"    // оплата подтверждена, места заняты, билеты созданы
	OutboxBookingRefundRequest   OutboxType = "booking.refund.request"   // запрос возврата денег: истёкший холд или возврат клиентом
	OutboxBookingRefundConfirmed OutboxType = "booking.refund.confirmed" // шлюз подтвердил возврат денег, нужно уведомить клиента
	OutboxBookingPromoApplied    OutboxType = "booking.promo.applied"    // промокод применён, цена брони пересчитана
	OutboxBookingPromoDenied     OutboxType = "booking.promo.denied"     // промокод отклонён случайной проверкой, попытка израсходована
)

// OutboxEvent представляет событие для transactional outbox
type Outbox struct {
	ID        OutboxID
	EventType OutboxType // например, "booking.created", "booking.pay.confirmed", "booking.expired"
	Payload   []byte
	CreatedAt time.Time
}

// NewOutboxEvent создаёт новое событие outbox.
// created_at проставляется автоматически (time.Now().UTC()), payload копируется,
// чтобы избежать алиасинга с вызывающим кодом.
func NewOutbox(eventType OutboxType, payload []byte) *Outbox {
	return NewOutboxAt(eventType, payload, time.Now())
}

// NewOutboxAt создаёт событие outbox с явно переданным временем создания.
// Нужен для детерминированных usecase-тестов и согласованности с now,
// который передаётся в доменные методы.
func NewOutboxAt(eventType OutboxType, payload []byte, now time.Time) *Outbox {
	var p []byte
	if payload != nil {
		p = make([]byte, len(payload))
		copy(p, payload)
	}

	return &Outbox{
		ID:        NewOutboxID(),
		EventType: eventType,
		Payload:   p,
		CreatedAt: now.UTC(),
	}
}

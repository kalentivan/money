package ports

import (
	"context"
	"errors"
	"github.com/google/uuid"
)

// Имена consumer'ов для таблицы inbox.
// Значение сохраняется в БД, поэтому менять его без миграции нельзя.
const (
	ConsumerConfirmPayment = "booking.payment.confirm"
	ConsumerConfirmRefund  = "booking.refund.confirm"
)

// InboxMessage — идентичность входящего события для дедупликации.
type InboxMessage struct {
	Consumer  string
	MessageID uuid.UUID
}

// NewInboxMessage собирает идентичность входящего события.
func NewInboxMessage(consumer string, messageID uuid.UUID) InboxMessage {
	return InboxMessage{Consumer: consumer, MessageID: messageID}
}

// IsValid сообщает, что событие можно проверять и фиксировать в inbox.
func (m InboxMessage) IsValid() bool {
	return m.Consumer != "" && m.MessageID != uuid.Nil
}

var (
	// ErrAlreadyProcessed — событие уже зафиксировано в inbox.
	// Ошибка терминальная: сообщение можно подтверждать (ack) без повторной обработки.
	ErrAlreadyProcessed = errors.New("событие уже обработано")
	// ErrInvalidInboxMessage — не переданы consumer или message_id.
	// Без них дедупликация невозможна, поэтому сообщение уходит в DLQ.
	ErrInvalidInboxMessage = errors.New("не передан идентификатор входящего сообщения")
)

// InboxRepository — предпроверка перед обработкой входящего события.
//
// Предпроверка лишь избавляет от лишней работы: две реплики сервиса могут
// увидеть пустую таблицу одновременно. Поэтому финальная проверка выполняется
// вставкой в inbox внутри той же транзакции, что и изменение данных
// (см. SavePaymentResultWithOutbox и ConfirmRefundWithOutbox).
type InboxRepository interface {
	// IsProcessed сообщает, фиксировалось ли сообщение для указанного consumer'а.
	IsProcessed(ctx context.Context, msg InboxMessage) (bool, error)
}

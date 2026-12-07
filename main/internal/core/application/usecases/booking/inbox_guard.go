package booking

import (
	"context"
	"fmt"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// ensureEventNotProcessed проверяет inbox перед обработкой входящего события.
//
// Это быстрая предпроверка: она избавляет от загрузки агрегатов и валидаций
// для уже обработанного сообщения. От гонки двух реплик защищает вставка
// в inbox внутри транзакции репозитория (см. ports.InboxRepository).
func ensureEventNotProcessed(
	ctx context.Context,
	inbox ports.InboxRepository,
	msg ports.InboxMessage,
) error {
	if !msg.IsValid() {
		return ports.ErrInvalidInboxMessage
	}

	processed, err := inbox.IsProcessed(ctx, msg)
	if err != nil {
		return err
	}
	if processed {
		return fmt.Errorf("%w: consumer %s, message %s", ports.ErrAlreadyProcessed, msg.Consumer, msg.MessageID)
	}
	return nil
}

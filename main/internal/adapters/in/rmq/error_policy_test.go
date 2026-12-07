package rmq

import (
	"errors"
	"fmt"
	"testing"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func TestPaymentConfirmationAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want DeliveryAction
	}{
		{
			name: "успешная обработка",
			err:  nil,
			want: DeliveryAck,
		},
		{
			name: "повторное подтверждение оплаты",
			err:  fmt.Errorf("confirm: %w", model.ErrBookingAlreadyPaid),
			want: DeliveryAck,
		},
		{
			name: "событие уже обработано",
			err:  fmt.Errorf("confirm: %w", ports.ErrAlreadyProcessed),
			want: DeliveryAck,
		},
		{
			name: "не передан message_id",
			err:  fmt.Errorf("confirm: %w", ports.ErrInvalidInboxMessage),
			want: DeliveryDeadLetter,
		},
		{
			name: "бронь нельзя оплатить",
			err:  fmt.Errorf("confirm: %w", model.ErrBookingNotPayable),
			want: DeliveryDeadLetter,
		},
		{
			name: "билет не создаётся",
			err:  fmt.Errorf("confirm: %w", model.ErrTicketCannotBeCreated),
			want: DeliveryDeadLetter,
		},
		{
			name: "бронь ещё не видна",
			err:  model.ErrNotFound,
			want: DeliveryRequeue,
		},
		{
			name: "временный сбой БД",
			err:  errors.New("db error"),
			want: DeliveryRequeue,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PaymentConfirmationAction(tc.err); got != tc.want {
				t.Fatalf("expected action %v, got %v", tc.want, got)
			}
		})
	}
}

func TestRefundConfirmationAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want DeliveryAction
	}{
		{
			name: "успешная обработка",
			err:  nil,
			want: DeliveryAck,
		},
		{
			name: "событие уже обработано",
			err:  fmt.Errorf("refund: %w", ports.ErrAlreadyProcessed),
			want: DeliveryAck,
		},
		{
			name: "возврат уже подтверждён",
			err:  fmt.Errorf("refund: %w", model.ErrBookingRefundAlreadyConfirmed),
			want: DeliveryAck,
		},
		{
			name: "бронь нельзя вернуть",
			err:  fmt.Errorf("refund: %w", model.ErrBookingNotRefundable),
			want: DeliveryDeadLetter,
		},
		{
			name: "сумма возврата не совпадает",
			err:  fmt.Errorf("refund: %w", model.ErrRefundAmountMismatch),
			want: DeliveryDeadLetter,
		},
		{
			name: "билет нельзя вернуть",
			err:  fmt.Errorf("refund: %w", model.ErrTicketCannotBeRefund),
			want: DeliveryDeadLetter,
		},
		{
			name: "не передан message_id",
			err:  fmt.Errorf("refund: %w", ports.ErrInvalidInboxMessage),
			want: DeliveryDeadLetter,
		},
		{
			name: "бронь ещё не видна",
			err:  model.ErrNotFound,
			want: DeliveryRequeue,
		},
		{
			name: "временный сбой БД",
			err:  errors.New("db error"),
			want: DeliveryRequeue,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RefundConfirmationAction(tc.err); got != tc.want {
				t.Fatalf("expected action %v, got %v", tc.want, got)
			}
		})
	}
}

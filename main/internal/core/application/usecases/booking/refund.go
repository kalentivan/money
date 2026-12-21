package booking

import (
	"context"
	"fmt"
	"time"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// RefundInput — входные данные сценария возврата билетов клиентом.
//
// Now передаётся явно для детерминированности проверки дедлайна возврата
// и времени outbox-события в тестах. Если поле не заполнено, используется текущее время.
type RefundInput struct {
	UserID    model.UserID
	BookingID model.BookingID
	Now       time.Time
}

// RefundUseCase инициирует возврат денег по оплаченной брони клиента.
//
// Usecase ничего не меняет в брони, билетах и местах: он проверяет доступ
// и правила возврата, после чего атомарно пишет в outbox событие
// booking.refund.request. Статусы меняются только после ответа платёжного
// шлюза — это делает ConfirmRefundUseCase.
type RefundUseCase struct {
	bookingRepo ports.BookingRepository
	userRepo    ports.UserRepository
	eventRepo   ports.EventRepository
}

func NewRefundUseCase(
	br ports.BookingRepository,
	ur ports.UserRepository,
	er ports.EventRepository,
) *RefundUseCase {
	return &RefundUseCase{
		bookingRepo: br,
		userRepo:    ur,
		eventRepo:   er,
	}
}

// Execute проверяет условия возврата и записывает заявку на возврат в outbox.
func (uc *RefundUseCase) Execute(
	ctx context.Context,
	in RefundInput,
) (*model.Booking, error) {
	now := uc.normalizeNow(in.Now)

	booking, tickets, err := uc.validateRequest(ctx, in, now)
	if err != nil {
		return nil, err
	}

	outbox, err := buildBookingRefundRequestOutbox(booking, tickets, RefundReasonClient, now)
	if err != nil {
		return nil, err
	}

	// Статус брони не меняется: заявка на возврат фиксируется
	// в той же транзакции, что и текущее состояние заказа.
	if err := uc.bookingRepo.UpdateWithOutbox(ctx, booking, outbox); err != nil {
		return nil, err
	}

	return booking, nil
}

// Check validates a refund without sending an external request.
func (uc *RefundUseCase) Check(ctx context.Context, in RefundInput) (*model.Booking, error) {
	booking, _, err := uc.validateRequest(ctx, in, uc.normalizeNow(in.Now))
	return booking, err
}

func (uc *RefundUseCase) validateRequest(ctx context.Context, in RefundInput, now time.Time) (*model.Booking, []*model.Ticket, error) {
	if err := uc.authorizeClient(ctx, in.UserID); err != nil {
		return nil, nil, err
	}

	booking, err := uc.loadOwnedBooking(ctx, in)
	if err != nil {
		return nil, nil, err
	}

	if booking.Status != model.BookingStatusPaid {
		return nil, nil, fmt.Errorf("%w: статус %s", model.ErrBookingNotRefundable, booking.Status)
	}

	tickets, err := uc.loadBookingTickets(ctx, booking)
	if err != nil {
		return nil, nil, err
	}

	event, err := uc.eventRepo.GetByID(ctx, booking.EventID)
	if err != nil {
		return nil, nil, err
	}
	if event == nil {
		return nil, nil, model.ErrNotFound
	}

	if err := ensureTicketsRefundable(tickets, now, event.StartTime); err != nil {
		return nil, nil, err
	}

	return booking, tickets, nil
}

func (uc *RefundUseCase) normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func (uc *RefundUseCase) authorizeClient(ctx context.Context, userID model.UserID) error {
	user, err := uc.userRepo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return model.ErrNotFound
	}
	if user.Role != model.RoleClient {
		return model.ErrForbidden
	}
	return nil
}

func (uc *RefundUseCase) loadOwnedBooking(
	ctx context.Context,
	in RefundInput,
) (*model.Booking, error) {
	booking, err := uc.bookingRepo.GetByID(ctx, in.BookingID)
	if err != nil {
		return nil, err
	}
	if booking == nil {
		return nil, model.ErrNotFound
	}
	if booking.UserID != in.UserID {
		// Не раскрываем существование чужой брони.
		return nil, model.ErrNotFound
	}
	return booking, nil
}

// loadBookingTickets загружает билеты брони и проверяет, что их набор полный.
// Возврат всегда идёт за всю бронь, поэтому «потерянный» билет — это
// расхождение данных, а не повод вернуть деньги частично.
func (uc *RefundUseCase) loadBookingTickets(
	ctx context.Context,
	booking *model.Booking,
) ([]*model.Ticket, error) {
	tickets, err := uc.bookingRepo.GetTicketsByBookingID(ctx, booking.ID)
	if err != nil {
		return nil, err
	}
	if len(tickets) == 0 || len(tickets) != len(booking.Seats) {
		return nil, fmt.Errorf(
			"%w: билетов %d, мест %d",
			model.ErrBookingNotRefundable, len(tickets), len(booking.Seats),
		)
	}
	return tickets, nil
}

func ensureTicketsRefundable(tickets []*model.Ticket, now, eventStart time.Time) error {
	for _, ticket := range tickets {
		if err := ticket.CanRefund(now, eventStart); err != nil {
			return fmt.Errorf("возврат билета %s: %w", uuid.UUID(ticket.ID).String(), err)
		}
	}
	return nil
}

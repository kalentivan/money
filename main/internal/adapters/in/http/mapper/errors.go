// Package mapper преобразует доменные ошибки и ошибки usecases в HTTP-статусы.
package mapper

import (
	"context"
	"errors"
	"net/http"

	chimw "github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/response"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// Ошибки транспортного уровня адаптера.
var (
	ErrPaymentUnavailable = errors.New("платёжный шлюз временно недоступен")
	ErrUnauthorized       = errors.New("отсутствует или некорректный X-User-Id")
	ErrBadRequest         = errors.New("некорректный запрос")
	ErrRouteNotFound      = errors.New("маршрут не найден")
	ErrMethodNotAllowed   = errors.New("метод не поддерживается")
	ErrNotReady           = errors.New("сервис не готов")
)

// Status возвращает HTTP-статус и безопасное описание ошибки.
func Status(err error) (int, string) {
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, ErrUnauthorized):
		return http.StatusUnauthorized, "missing or invalid X-User-Id"
	case errors.Is(err, ErrBadRequest):
		return http.StatusBadRequest, "invalid request"
	case errors.Is(err, ErrRouteNotFound):
		return http.StatusNotFound, "route not found"
	case errors.Is(err, ErrMethodNotAllowed):
		return http.StatusMethodNotAllowed, "method not allowed"
	case errors.Is(err, ErrPaymentUnavailable):
		return http.StatusServiceUnavailable, "payment checkout unavailable"
	case errors.Is(err, ErrNotReady):
		return http.StatusServiceUnavailable, "service is not ready"
	case errors.Is(err, model.ErrForbidden):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, model.ErrNotFound):
		return http.StatusNotFound, "not found"
	case errors.Is(err, booking.ErrActiveBookingsLimitExceeded):
		return http.StatusConflict, "active bookings limit exceeded"
	case errors.Is(err, booking.ErrEventNotAvailable):
		return http.StatusConflict, "event is not available for booking"
	case errors.Is(err, model.ErrEventAlreadyStarted),
		errors.Is(err, model.ErrEventOverlaps),
		errors.Is(err, model.ErrBookingExpired),
		errors.Is(err, model.ErrBookingAlreadyPaid),
		errors.Is(err, model.ErrBookingNotPayable),
		errors.Is(err, model.ErrBookingNotRefundable),
		errors.Is(err, model.ErrTicketCannotBeRefund):
		return http.StatusConflict, "conflict with current state"
	case errors.Is(err, model.ErrEventCannotBeCreated),
		errors.Is(err, model.ErrInvalidCapacity),
		errors.Is(err, model.ErrInvalidValue),
		errors.Is(err, model.ErrBookingCannotBeCreated),
		errors.Is(err, model.ErrBookingApplyPromo),
		errors.Is(err, model.ErrBookingPay),
		errors.Is(err, model.ErrBookingCancel),
		errors.Is(err, model.ErrTicketCannotBeCreated):
		return http.StatusUnprocessableEntity, "invalid domain state"
	default:
		return http.StatusInternalServerError, "internal server error"
	}
}

// WriteError пишет Problem JSON и фиксирует ошибку в текущем спане.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	status, detail := Status(err)

	span := trace.SpanFromContext(r.Context())
	if span.SpanContext().IsValid() {
		span.SetAttributes(attribute.Int("http.status_code", status))
		if status >= http.StatusInternalServerError {
			span.RecordError(err)
			span.SetStatus(codes.Error, http.StatusText(status))
		}
	}

	problem := dto.Problem{
		Type:      "about:blank",
		Title:     http.StatusText(status),
		Status:    status,
		Detail:    detail,
		RequestID: chimw.GetReqID(r.Context()),
		TraceID:   traceID(r.Context()),
	}
	response.Problem(w, problem)
}

func traceID(ctx context.Context) string {
	spanCtx := trace.SpanFromContext(ctx).SpanContext()
	if !spanCtx.IsValid() {
		return ""
	}
	return spanCtx.TraceID().String()
}

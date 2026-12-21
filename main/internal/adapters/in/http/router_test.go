package inhttp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	inhttp "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/handlers"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/identity"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type eventCreatorFake struct {
	fn func(context.Context, event.CreateInput) (model.EventID, error)
}

func (f *eventCreatorFake) Execute(ctx context.Context, in event.CreateInput) (model.EventID, error) {
	if f.fn == nil {
		return model.EventID{}, nil
	}
	return f.fn(ctx, in)
}

type eventAfishaFake struct {
	fn func(context.Context, event.GetAfishaInput) (*event.GetAfishaResult, error)
}

func (f *eventAfishaFake) Execute(
	ctx context.Context, in event.GetAfishaInput,
) (*event.GetAfishaResult, error) {
	if f.fn == nil {
		return &event.GetAfishaResult{Events: []*model.Event{}, Limit: 20}, nil
	}
	return f.fn(ctx, in)
}

type eventCustomerFake struct {
	fn func(context.Context, event.GetForCustomerInput) (*model.Event, error)
}

func (f *eventCustomerFake) Execute(ctx context.Context, in event.GetForCustomerInput) (*model.Event, error) {
	if f.fn == nil {
		return nil, model.ErrNotFound
	}
	return f.fn(ctx, in)
}

type eventOwnerFake struct {
	fn func(context.Context, event.GetForOwnerInput) (*model.Event, error)
}

func (f *eventOwnerFake) Execute(ctx context.Context, in event.GetForOwnerInput) (*model.Event, error) {
	if f.fn == nil {
		return nil, model.ErrNotFound
	}
	return f.fn(ctx, in)
}

type eventCancellerFake struct {
	fn func(context.Context, event.CancelInput) error
}

func (f *eventCancellerFake) Execute(ctx context.Context, in event.CancelInput) error {
	if f.fn == nil {
		return nil
	}
	return f.fn(ctx, in)
}

type bookingCreatorFake struct {
	fn func(context.Context, booking.CreateInput) (*model.Booking, error)
}

func (f *bookingCreatorFake) Execute(ctx context.Context, in booking.CreateInput) (*model.Booking, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, in)
}

type bookingPayerFake struct {
	fn func(context.Context, booking.PayInput) (*model.Booking, error)
}

func (f *bookingPayerFake) Execute(ctx context.Context, in booking.PayInput) (*model.Booking, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, in)
}

type bookingCancellerFake struct {
	fn func(context.Context, booking.CancelInput) (*model.Booking, error)
}

func (f *bookingCancellerFake) Execute(ctx context.Context, in booking.CancelInput) (*model.Booking, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, in)
}

type bookingRefunderFake struct {
	fn func(context.Context, booking.RefundInput) (*model.Booking, error)
}

func (f *bookingRefunderFake) Execute(ctx context.Context, in booking.RefundInput) (*model.Booking, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, in)
}

type promoApplierFake struct {
	fn func(context.Context, booking.ApplyPromoCodeInput) (*model.Booking, error)
}

func (f *promoApplierFake) Execute(ctx context.Context, in booking.ApplyPromoCodeInput) (*model.Booking, error) {
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(ctx, in)
}

type fakes struct {
	eventCreate   *eventCreatorFake
	eventAfisha   *eventAfishaFake
	eventCustomer *eventCustomerFake
	eventOwner    *eventOwnerFake
	eventCancel   *eventCancellerFake
	bookingCreate *bookingCreatorFake
	bookingPay    *bookingPayerFake
	bookingCancel *bookingCancellerFake
	bookingRefund *bookingRefunderFake
	bookingPromo  *promoApplierFake
}

func newFakes() *fakes {
	return &fakes{
		eventCreate:   &eventCreatorFake{},
		eventAfisha:   &eventAfishaFake{},
		eventCustomer: &eventCustomerFake{},
		eventOwner:    &eventOwnerFake{},
		eventCancel:   &eventCancellerFake{},
		bookingCreate: &bookingCreatorFake{},
		bookingPay:    &bookingPayerFake{},
		bookingCancel: &bookingCancellerFake{},
		bookingRefund: &bookingRefunderFake{},
		bookingPromo:  &promoApplierFake{},
	}
}

func (f *fakes) dependencies() inhttp.Dependencies {
	return inhttp.Dependencies{
		Events: &handlers.Events{
			Creator:      f.eventCreate,
			AfishaLister: f.eventAfisha,
			ForCustomer:  f.eventCustomer,
			ForOwner:     f.eventOwner,
			Canceller:    f.eventCancel,
		},
		Bookings: &handlers.Bookings{
			Creator:      f.bookingCreate,
			Payer:        f.bookingPay,
			Canceller:    f.bookingCancel,
			Refunder:     f.bookingRefund,
			PromoApplier: f.bookingPromo,
		},
	}
}

func newRouter(f *fakes) http.Handler {
	return inhttp.NewRouter(inhttp.Config{DocsEnabled: true}, f.dependencies())
}

func do(t *testing.T, handler http.Handler, method, path, body string, userID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if userID != "" {
		req.Header.Set(identity.Header, userID)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func userIDString() string { return uuid.New().String() }

func testEvent(owner model.UserID) *model.Event {
	eventID := model.EventID(uuid.New())
	return &model.Event{
		ID:          eventID,
		OwnerID:     owner,
		Title:       "Concert",
		Description: "Live music",
		StartTime:   time.Date(2027, 6, 1, 19, 0, 0, 0, time.UTC),
		Duration:    2 * time.Hour,
		Capacity:    2,
		Status:      model.EventStatusPlanned,
		Seats: []*model.Seat{{
			ID:      model.SeatID(uuid.New()),
			EventID: eventID,
			Row:     "A",
			Number:  "1",
			Price:   100,
			Status:  model.SeatStatusFree,
		}},
	}
}

func testBooking(user model.UserID) *model.Booking {
	eventID := model.EventID(uuid.New())
	return &model.Booking{
		ID:         model.BookingID(uuid.New()),
		UserID:     model.UserID(user),
		EventID:    eventID,
		Seats:      []model.Seat{{ID: model.SeatID(uuid.New()), EventID: eventID, Row: "A", Number: "1", Price: 100, Status: model.SeatStatusBooked}},
		Status:     model.BookingStatusPending,
		TotalPrice: 100,
		ExpiresAt:  time.Date(2027, 6, 1, 19, 10, 0, 0, time.UTC),
		CreatedAt:  time.Date(2027, 6, 1, 19, 0, 0, 0, time.UTC),
	}
}

func parseProblem(t *testing.T, rec *httptest.ResponseRecorder) dto.Problem {
	t.Helper()
	var problem dto.Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	return problem
}

func TestRouter_CreateEventSuccess(t *testing.T) {
	f := newFakes()
	userUUID := uuid.New()
	wantID := model.EventID(uuid.New())
	var got event.CreateInput
	f.eventCreate.fn = func(_ context.Context, in event.CreateInput) (model.EventID, error) {
		got = in
		return wantID, nil
	}

	body := `{"title":"Concert","description":"Live","start_time":"2027-06-01T19:00:00Z","duration_sec":7200,"capacity":10,"base_price":100}`
	rec := do(t, newRouter(f), http.MethodPost, "/api/v1/events", body, userUUID.String())

	require.Equal(t, http.StatusCreated, rec.Code)
	require.JSONEq(t, `{"id":"`+uuid.UUID(wantID).String()+`"}`, rec.Body.String())
	require.Equal(t, model.UserID(userUUID), got.OwnerID)
	require.Equal(t, "Concert", got.Title)
	require.Equal(t, 2*time.Hour, got.Duration)
	require.Equal(t, 10, got.Capacity)
	require.Equal(t, model.Money(100), got.BasePrice)
	require.True(t, got.Now.IsZero(), "HTTP не должен передавать Now в usecase")
}

func TestRouter_Afisha(t *testing.T) {
	user := uuid.New()
	eventModel := testEvent(model.UserID(user))

	t.Run("defaults and projection", func(t *testing.T) {
		f := newFakes()
		var got event.GetAfishaInput
		f.eventAfisha.fn = func(_ context.Context, in event.GetAfishaInput) (*event.GetAfishaResult, error) {
			got = in
			return &event.GetAfishaResult{
				Events: []*model.Event{eventModel},
				Total:  7,
				Limit:  in.Limit,
				Offset: in.Offset,
			}, nil
		}
		rec := do(t, newRouter(f), http.MethodGet, "/api/v1/events", "", user.String())

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, model.UserID(user), got.UserID)
		require.Equal(t, event.DefaultAfishaLimit, got.Limit)
		require.Zero(t, got.Offset)
		require.True(t, got.Now.IsZero(), "HTTP не должен передавать Now в usecase")

		var body dto.EventAfishaResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, 7, body.Total)
		require.Equal(t, event.DefaultAfishaLimit, body.Limit)
		require.Zero(t, body.Offset)
		require.Len(t, body.Events, 1)
		require.Equal(t, uuid.UUID(eventModel.ID).String(), body.Events[0].ID)
		require.Equal(t, "Concert", body.Events[0].Title)
		require.Equal(t, int64(7200), body.Events[0].DurationSec)
		require.Equal(t, 2, body.Events[0].Capacity)
		require.Equal(t, int64(100), body.Events[0].MinPrice)
		require.Equal(t, 1, body.Events[0].AvailableSeats)
		require.NotContains(t, rec.Body.String(), "owner_id")
		require.NotContains(t, rec.Body.String(), `"seats"`, "афиша не отдаёт схему мест")
	})

	t.Run("explicit pagination", func(t *testing.T) {
		f := newFakes()
		var got event.GetAfishaInput
		f.eventAfisha.fn = func(_ context.Context, in event.GetAfishaInput) (*event.GetAfishaResult, error) {
			got = in
			return &event.GetAfishaResult{
				Events: []*model.Event{},
				Total:  42,
				Limit:  in.Limit,
				Offset: in.Offset,
			}, nil
		}
		rec := do(t, newRouter(f), http.MethodGet, "/api/v1/events?limit=5&offset=10", "", user.String())

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, 5, got.Limit)
		require.Equal(t, 10, got.Offset)

		var body dto.EventAfishaResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, 42, body.Total)
		require.Equal(t, 5, body.Limit)
		require.Equal(t, 10, body.Offset)
		require.Empty(t, body.Events)
	})

	t.Run("user id required", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodGet, "/api/v1/events", "", "")
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Equal(t, "missing or invalid X-User-Id", parseProblem(t, rec).Detail)
	})

	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "not found", err: model.ErrNotFound, wantStatus: http.StatusNotFound},
		{name: "forbidden", err: model.ErrForbidden, wantStatus: http.StatusForbidden},
		{name: "internal", err: errors.New("secret db password"), wantStatus: http.StatusInternalServerError},
	} {
		t.Run("error "+tc.name, func(t *testing.T) {
			f := newFakes()
			f.eventAfisha.fn = func(context.Context, event.GetAfishaInput) (*event.GetAfishaResult, error) {
				return nil, tc.err
			}
			rec := do(t, newRouter(f), http.MethodGet, "/api/v1/events", "", user.String())

			require.Equal(t, tc.wantStatus, rec.Code)
			require.NotContains(t, rec.Body.String(), "secret db password")
		})
	}
}

func TestRouter_UserIDRequired(t *testing.T) {
	target := "/api/v1/events/" + uuid.New().String()

	for _, tc := range []struct {
		name   string
		header string
	}{
		{name: "missing", header: ""},
		{name: "invalid", header: "not-a-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newRouter(newFakes()), http.MethodGet, target, "", tc.header)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
			problem := parseProblem(t, rec)
			require.Equal(t, "missing or invalid X-User-Id", problem.Detail)
			require.NotEmpty(t, problem.RequestID)
		})
	}
}

func TestRouter_ErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantDetail string
	}{
		{name: "forbidden", err: model.ErrForbidden, wantStatus: http.StatusForbidden, wantDetail: "forbidden"},
		{name: "not found", err: model.ErrNotFound, wantStatus: http.StatusNotFound, wantDetail: "not found"},
		{name: "conflict", err: model.ErrBookingExpired, wantStatus: http.StatusConflict, wantDetail: "conflict with current state"},
		{name: "unprocessable", err: model.ErrInvalidCapacity, wantStatus: http.StatusUnprocessableEntity, wantDetail: "invalid domain state"},
		{name: "limit", err: booking.ErrActiveBookingsLimitExceeded, wantStatus: http.StatusConflict, wantDetail: "active bookings limit exceeded"},
		{name: "internal", err: errors.New("secret db password"), wantStatus: http.StatusInternalServerError, wantDetail: "internal server error"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakes()
			f.eventOwner.fn = func(context.Context, event.GetForOwnerInput) (*model.Event, error) {
				return nil, tc.err
			}
			rec := do(t, newRouter(f), http.MethodGet,
				"/api/v1/owner/events/"+uuid.New().String(), "", userIDString())

			require.Equal(t, tc.wantStatus, rec.Code)
			problem := parseProblem(t, rec)
			require.Equal(t, tc.wantDetail, problem.Detail)
			require.NotContains(t, rec.Body.String(), "secret db password")
		})
	}
}

func TestRouter_Validation(t *testing.T) {
	validEventID := uuid.New().String()
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "broken json", method: http.MethodPost, path: "/api/v1/events", body: `{"title":`},
		{name: "unknown field", method: http.MethodPost, path: "/api/v1/events", body: `{"title":"T","duration_sec":1,"capacity":1,"base_price":1,"extra":1}`},
		{name: "empty title", method: http.MethodPost, path: "/api/v1/events", body: `{"title":"","duration_sec":1,"capacity":1,"base_price":1}`},
		{name: "invalid duration", method: http.MethodPost, path: "/api/v1/events", body: `{"title":"T","duration_sec":0,"capacity":1,"base_price":1}`},
		{name: "afisha limit zero", method: http.MethodGet, path: "/api/v1/events?limit=0"},
		{name: "afisha limit too large", method: http.MethodGet, path: "/api/v1/events?limit=101"},
		{name: "afisha limit not a number", method: http.MethodGet, path: "/api/v1/events?limit=abc"},
		{name: "afisha negative offset", method: http.MethodGet, path: "/api/v1/events?offset=-1"},
		{name: "afisha offset not a number", method: http.MethodGet, path: "/api/v1/events?offset=abc"},
		{name: "bad event id", method: http.MethodGet, path: "/api/v1/events/not-a-uuid"},
		{name: "bad booking id", method: http.MethodPost, path: "/api/v1/bookings/not-a-uuid/pay"},
		{
			name:   "empty seats",
			method: http.MethodPost,
			path:   "/api/v1/bookings",
			body:   `{"event_id":"` + validEventID + `","seat_ids":[]}`,
		},
		{
			name:   "bad seat id",
			method: http.MethodPost,
			path:   "/api/v1/bookings",
			body:   `{"event_id":"` + validEventID + `","seat_ids":["nope"]}`,
		},
		{
			name:   "empty promo",
			method: http.MethodPost,
			path:   "/api/v1/bookings/" + uuid.New().String() + "/promo",
			body:   `{"promo_code":"  "}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, newRouter(newFakes()), tc.method, tc.path, tc.body, userIDString())
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Equal(t, "invalid request", parseProblem(t, rec).Detail)
		})
	}
}

func TestRouter_BookingRoutes(t *testing.T) {
	user := uuid.New()
	bookingUUID := model.BookingID(uuid.New())
	result := testBooking(model.UserID(user))

	t.Run("create", func(t *testing.T) {
		f := newFakes()
		var got booking.CreateInput
		f.bookingCreate.fn = func(_ context.Context, in booking.CreateInput) (*model.Booking, error) {
			got = in
			return result, nil
		}
		eventUUID := uuid.New()
		seatUUID := uuid.New()
		body := `{"event_id":"` + eventUUID.String() + `","seat_ids":["` + seatUUID.String() + `"]}`
		rec := do(t, newRouter(f), http.MethodPost, "/api/v1/bookings", body, user.String())

		require.Equal(t, http.StatusCreated, rec.Code)
		require.Equal(t, model.EventID(eventUUID), got.EventID)
		require.Equal(t, []model.SeatID{model.SeatID(seatUUID)}, got.SeatIDs)
		var responseBody dto.BookingResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &responseBody))
		require.Equal(t, uuid.UUID(result.ID).String(), responseBody.ID)
		require.Len(t, responseBody.Seats, 1)
	})

	tests := []struct {
		name       string
		path       string
		wantStatus int
		setup      func(*fakes, *bool)
	}{
		{
			name:       "pay",
			path:       "/api/v1/bookings/" + uuid.UUID(bookingUUID).String() + "/pay",
			wantStatus: http.StatusAccepted,
			setup: func(f *fakes, called *bool) {
				f.bookingPay.fn = func(_ context.Context, in booking.PayInput) (*model.Booking, error) {
					*called = true
					require.Equal(t, bookingUUID, in.BookingID)
					return result, nil
				}
			},
		},
		{
			name:       "cancel",
			path:       "/api/v1/bookings/" + uuid.UUID(bookingUUID).String() + "/cancel",
			wantStatus: http.StatusOK,
			setup: func(f *fakes, called *bool) {
				f.bookingCancel.fn = func(_ context.Context, in booking.CancelInput) (*model.Booking, error) {
					*called = true
					require.Equal(t, bookingUUID, in.BookingID)
					return result, nil
				}
			},
		},
		{
			name:       "refund",
			path:       "/api/v1/bookings/" + uuid.UUID(bookingUUID).String() + "/refund",
			wantStatus: http.StatusAccepted,
			setup: func(f *fakes, called *bool) {
				f.bookingRefund.fn = func(_ context.Context, in booking.RefundInput) (*model.Booking, error) {
					*called = true
					require.Equal(t, bookingUUID, in.BookingID)
					return result, nil
				}
			},
		},
		{
			name:       "promo",
			path:       "/api/v1/bookings/" + uuid.UUID(bookingUUID).String() + "/promo",
			wantStatus: http.StatusOK,
			setup: func(f *fakes, called *bool) {
				f.bookingPromo.fn = func(_ context.Context, in booking.ApplyPromoCodeInput) (*model.Booking, error) {
					*called = true
					require.Equal(t, "SUMMER10", in.PromoCode)
					return result, nil
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakes()
			called := false
			tc.setup(f, &called)
			rec := do(t, newRouter(f), http.MethodPost, tc.path, `{"promo_code":"SUMMER10"}`, user.String())
			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			require.True(t, called)
		})
	}
}

func TestRouter_EventViewsAndCancel(t *testing.T) {
	owner := uuid.New()
	eventModel := testEvent(model.UserID(owner))

	t.Run("customer", func(t *testing.T) {
		f := newFakes()
		f.eventCustomer.fn = func(_ context.Context, in event.GetForCustomerInput) (*model.Event, error) {
			require.Equal(t, eventModel.ID, in.EventID)
			return eventModel, nil
		}
		rec := do(t, newRouter(f), http.MethodGet,
			"/api/v1/events/"+uuid.UUID(eventModel.ID).String(), "", userIDString())
		require.Equal(t, http.StatusOK, rec.Code)
		require.NotContains(t, rec.Body.String(), "owner_id")
	})

	t.Run("owner", func(t *testing.T) {
		f := newFakes()
		f.eventOwner.fn = func(_ context.Context, in event.GetForOwnerInput) (*model.Event, error) {
			require.Equal(t, eventModel.ID, in.EventID)
			return eventModel, nil
		}
		rec := do(t, newRouter(f), http.MethodGet,
			"/api/v1/owner/events/"+uuid.UUID(eventModel.ID).String(), "", owner.String())
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Body.String(), "owner_id")
	})

	t.Run("cancel", func(t *testing.T) {
		f := newFakes()
		called := false
		f.eventCancel.fn = func(_ context.Context, in event.CancelInput) error {
			called = true
			require.Equal(t, eventModel.ID, in.EventID)
			return nil
		}
		rec := do(t, newRouter(f), http.MethodPost,
			"/api/v1/events/"+uuid.UUID(eventModel.ID).String()+"/cancel", "", owner.String())
		require.Equal(t, http.StatusNoContent, rec.Code)
		require.True(t, called)
	})
}

func TestRouter_InfrastructureRoutes(t *testing.T) {
	t.Run("healthz", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodGet, "/healthz", "", "")
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("readyz success", func(t *testing.T) {
		cfg := inhttp.Config{HealthCheck: func(context.Context) error { return nil }}
		rec := do(t, inhttp.NewRouter(cfg, newFakes().dependencies()), http.MethodGet, "/readyz", "", "")
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("readyz failure", func(t *testing.T) {
		cfg := inhttp.Config{HealthCheck: func(context.Context) error { return errors.New("db down") }}
		rec := do(t, inhttp.NewRouter(cfg, newFakes().dependencies()), http.MethodGet, "/readyz", "", "")
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Equal(t, "service is not ready", parseProblem(t, rec).Detail)
	})

	t.Run("swagger json", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodGet, "/api/v1/docs/swagger.json", "", "")
		require.Equal(t, http.StatusOK, rec.Code)

		var spec struct {
			BasePath string                    `json:"basePath"`
			Paths    map[string]map[string]any `json:"paths"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &spec))
		require.Equal(t, "/api/v1", spec.BasePath)
		for _, path := range []string{
			"/events/{event_id}",
			"/owner/events/{event_id}",
			"/events/{event_id}/cancel",
			"/bookings",
			"/bookings/{booking_id}/pay",
			"/bookings/{booking_id}/cancel",
			"/bookings/{booking_id}/refund",
			"/bookings/{booking_id}/promo",
		} {
			require.Contains(t, spec.Paths, path)
		}
		require.Contains(t, spec.Paths["/events"], "get")
		require.Contains(t, spec.Paths["/events"], "post")
	})

	t.Run("swagger ui", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodGet, "/api/v1/docs/index.html", "", "")
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("unknown version", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodGet, "/api/v2/events/"+uuid.New().String(), "", userIDString())
		require.Equal(t, http.StatusNotFound, rec.Code)
		require.Equal(t, "route not found", parseProblem(t, rec).Detail)
	})

	t.Run("method not allowed", func(t *testing.T) {
		rec := do(t, newRouter(newFakes()), http.MethodPut, "/api/v1/events", `{}`, userIDString())
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	})
}

func TestOpenTelemetrySpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previousProvider := otel.GetTracerProvider()
	previousPropagator := otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}))
	defer func() {
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
	}()

	server := inhttp.New(inhttp.Config{}, newFakes().dependencies())

	rec := do(t, server.Handler(), http.MethodGet, "/healthz", "", "")
	require.Equal(t, http.StatusOK, rec.Code)

	const wantTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events/"+uuid.New().String(), nil)
	req.Header.Set(identity.Header, userIDString())
	req.Header.Set("traceparent", "00-"+wantTraceID+"-00f067aa0ba902b7-01")
	rec = httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code)
	problem := parseProblem(t, rec)
	require.Equal(t, wantTraceID, problem.TraceID)

	spans := recorder.Ended()
	require.Len(t, spans, 1, "healthz должен быть исключён из инструментации")
	require.Equal(t, wantTraceID, spans[0].SpanContext().TraceID().String())
	require.Contains(t, spans[0].Name(), "GET")
}

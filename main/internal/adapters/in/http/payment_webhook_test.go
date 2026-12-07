package httpadapter

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type verifierFunc func(context.Context, uuid.UUID, model.BookingID, model.Money, string) (ports.Invoice, error)

func (f verifierFunc) Verify(ctx context.Context, paymentID uuid.UUID, bookingID model.BookingID, amount model.Money, currency string) (ports.Invoice, error) {
	return f(ctx, paymentID, bookingID, amount, currency)
}

type confirmerFunc func(context.Context, booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error)

func (f confirmerFunc) Execute(ctx context.Context, input booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error) {
	return f(ctx, input)
}

func signPayload(t *testing.T, raw, secret string) string {
	t.Helper()
	payload, err := canonicalJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestPaymentWebhook(t *testing.T) {
	paymentID, bookingID := uuid.New(), uuid.New()
	raw := fmt.Sprintf(`{"amount":1500.0,"payment_id":%q,"reference":%q,"status":"paid"}`, paymentID.String(), bookingID.String())
	tests := []struct {
		name                  string
		verifyErr, confirmErr error
		wantStatus            int
		wantConfirm           bool
	}{
		{name: "success", wantStatus: http.StatusOK, wantConfirm: true},
		{name: "duplicate inbox event", confirmErr: fmt.Errorf("wrapped: %w", ports.ErrAlreadyProcessed), wantStatus: http.StatusOK, wantConfirm: true},
		{name: "booking already paid", confirmErr: model.ErrBookingAlreadyPaid, wantStatus: http.StatusOK, wantConfirm: true},
		{name: "unknown invoice", verifyErr: fmt.Errorf("wrapped: %w", model.ErrNotFound), wantStatus: http.StatusNotFound},
		{name: "amount mismatch", verifyErr: ports.ErrPaymentMismatch, wantStatus: http.StatusBadRequest},
		{name: "repository unavailable", verifyErr: errors.New("database unavailable"), wantStatus: http.StatusServiceUnavailable},
		{name: "confirmation not committed", confirmErr: errors.New("commit failed"), wantStatus: http.StatusServiceUnavailable, wantConfirm: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			confirmed := false
			verifier := verifierFunc(func(_ context.Context, pid uuid.UUID, bid model.BookingID, amount model.Money, currency string) (ports.Invoice, error) {
				if pid != paymentID || uuid.UUID(bid) != bookingID || amount != 1500 || currency != "" {
					t.Error("decoded provider data changed")
				}
				return ports.Invoice{}, tt.verifyErr
			})
			confirmer := confirmerFunc(func(_ context.Context, input booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error) {
				confirmed = true
				if uuid.UUID(input.BookingID) != bookingID || input.MessageID != paymentID {
					t.Error("confirmation identity changed")
				}
				return nil, nil, tt.confirmErr
			})
			handler, err := NewPaymentWebhook("secret", verifier, confirmer)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(raw))
			request.Header.Set("X-Signature", signPayload(t, raw, "secret"))
			request.Header.Set("X-Payment-ID", paymentID.String())
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tt.wantStatus || confirmed != tt.wantConfirm {
				t.Fatalf("status=%d confirmed=%v; want %d/%v", response.Code, confirmed, tt.wantStatus, tt.wantConfirm)
			}
		})
	}
}

func TestWebhookRejectsInvalidInputBeforeUseCases(t *testing.T) {
	paymentID, bookingID := uuid.New(), uuid.New()
	valid := fmt.Sprintf(`{"amount":1500.0,"payment_id":%q,"reference":%q,"status":"paid"}`, paymentID.String(), bookingID.String())
	tests := []struct {
		name, method, body, headerID string
		badSignature                 bool
		wantStatus                   int
	}{
		{name: "wrong method", method: http.MethodGet, body: valid, wantStatus: http.StatusMethodNotAllowed},
		{name: "body too large", method: http.MethodPost, body: strings.Repeat("x", maxWebhookBytes+1), wantStatus: http.StatusRequestEntityTooLarge},
		{name: "malformed JSON", method: http.MethodPost, body: "{", wantStatus: http.StatusBadRequest},
		{name: "missing signature", method: http.MethodPost, body: valid, badSignature: true, wantStatus: http.StatusForbidden},
		{name: "header mismatch", method: http.MethodPost, body: valid, headerID: uuid.NewString(), wantStatus: http.StatusBadRequest},
		{name: "fractional amount", method: http.MethodPost, body: strings.Replace(valid, "1500.0", "1500.5", 1), headerID: paymentID.String(), wantStatus: http.StatusBadRequest},
		{name: "huge exponent", method: http.MethodPost, body: strings.Replace(valid, "1500.0", "1e999999999", 1), headerID: paymentID.String(), wantStatus: http.StatusBadRequest},
		{name: "unsupported status", method: http.MethodPost, body: strings.Replace(valid, `"paid"`, `"failed"`, 1), headerID: paymentID.String(), wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verifier := verifierFunc(func(context.Context, uuid.UUID, model.BookingID, model.Money, string) (ports.Invoice, error) {
				t.Error("invalid webhook reached verifier")
				return ports.Invoice{}, nil
			})
			confirmer := confirmerFunc(func(context.Context, booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error) {
				t.Error("invalid webhook reached confirmer")
				return nil, nil, nil
			})
			handler, err := NewPaymentWebhook("secret", verifier, confirmer)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(tt.method, "/webhook", strings.NewReader(tt.body))
			request.Header.Set("X-Payment-ID", tt.headerID)
			if tt.body != "{" && len(tt.body) <= maxWebhookBytes && !tt.badSignature {
				request.Header.Set("X-Signature", signPayload(t, tt.body, "secret"))
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tt.wantStatus {
				t.Fatalf("status=%d, want %d", response.Code, tt.wantStatus)
			}
			if tt.method != http.MethodPost && response.Header().Get("Allow") != http.MethodPost {
				t.Fatal("405 response must advertise POST")
			}
		})
	}
}

func TestCanonicalJSONMatchesProvider(t *testing.T) {
	raw := []byte(`{"status":"paid","card_mask":"é😀<&>","amount":1500.0,"timestamp":null}`)
	want := `{"amount": 1500.0, "card_mask": "\u00e9\ud83d\ude00<&>", "status": "paid", "timestamp": null}`
	got, err := canonicalJSON(raw)
	if err != nil || string(got) != want {
		t.Fatalf("canonical JSON=%s error=%v; want %s", got, err, want)
	}
}

func TestParseAmount(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  model.Money
		valid bool
	}{{"1500.0", 1500, true}, {"1.5e3", 1500, true}, {"9223372036854775807", 9223372036854775807, true}, {"0", 0, false}, {"-1", 0, false}, {"1.5", 0, false}, {"1e999999999", 0, false}, {"1/1", 0, false}, {"9223372036854775808", 0, false}} {
		t.Run(tt.value, func(t *testing.T) {
			got, err := parseAmount(json.Number(tt.value))
			if (err == nil) != tt.valid || got != tt.want {
				t.Fatalf("amount=%d error=%v, want %d valid=%v", got, err, tt.want, tt.valid)
			}
		})
	}
}

// Real use-case contract: duplicates must not issue another ticket.
type confirmationFixture struct {
	ports.BookingRepository
	booking   *model.Booking
	saved     int
	processed bool
}

func (f *confirmationFixture) GetByID(context.Context, model.BookingID) (*model.Booking, error) {
	return f.booking, nil
}
func (f *confirmationFixture) IsProcessed(context.Context, ports.InboxMessage) (bool, error) {
	return f.processed, nil
}
func (f *confirmationFixture) SavePaymentResultWithOutbox(_ context.Context, message ports.InboxMessage, _ *model.Booking, tickets []*model.Ticket, event *ports.Outbox) error {
	if !message.IsValid() || len(tickets) != 1 || event.EventType != ports.OutboxBookingPayConfirmed {
		return errors.New("unexpected confirmation")
	}
	f.saved++
	f.processed = true
	return nil
}
func TestSignedWebhookCallsOriginalConfirmationOnce(t *testing.T) {
	eventID := model.NewEventID()
	seat := model.Seat{ID: model.NewSeatID(), EventID: eventID, Status: model.SeatStatusFree, Price: 1500}
	book, err := model.NewBooking(model.NewUserID(), eventID, []model.Seat{seat}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fixture := &confirmationFixture{booking: book}
	paymentID := uuid.New()
	verifier := verifierFunc(func(context.Context, uuid.UUID, model.BookingID, model.Money, string) (ports.Invoice, error) {
		return ports.Invoice{}, nil
	})
	handler, err := NewPaymentWebhook("secret", verifier, booking.NewConfirmPaymentUseCase(fixture, fixture))
	if err != nil {
		t.Fatal(err)
	}
	// This literal is already Python's canonical representation; compute the test
	// signature independently from the canonicalization implementation.
	raw := fmt.Sprintf(`{"amount": 1500.0, "payment_id": "%s", "reference": "%s", "status": "paid"}`, paymentID, uuid.UUID(book.ID))
	mac := hmac.New(sha256.New, []byte("secret"))
	_, _ = mac.Write([]byte(raw))
	for range 2 {
		request := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(raw))
		request.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
		request.Header.Set("X-Payment-ID", paymentID.String())
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("callback HTTP %d: %s", response.Code, response.Body.String())
		}
	}
	if fixture.saved != 1 {
		t.Fatalf("confirmation saves=%d, want 1", fixture.saved)
	}
}

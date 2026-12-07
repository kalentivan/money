package httpadapter

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

const maxWebhookBytes = 64 << 10

var (
	errInvalidSignature = errors.New("invalid payment signature")
	errInvalidWebhook   = errors.New("invalid payment notification")
)

type InvoiceVerifier interface {
	Verify(context.Context, uuid.UUID, model.BookingID, model.Money, string) (ports.Invoice, error)
}

type PaymentConfirmer interface {
	Execute(context.Context, booking.ConfirmPaymentInput) (*model.Booking, []*model.Ticket, error)
}

// PaymentWebhook verifies provider input and delegates the state transition to
// the existing use case. It contains no booking SQL or ticket issuance logic.
type PaymentWebhook struct {
	secret   string
	payments InvoiceVerifier
	confirm  PaymentConfirmer
}

func NewPaymentWebhook(secret string, payments InvoiceVerifier, confirm PaymentConfirmer) (*PaymentWebhook, error) {
	if secret == "" || payments == nil || confirm == nil {
		return nil, errors.New("payment webhook: secret, verifier and confirmer are required")
	}
	return &PaymentWebhook{secret: secret, payments: payments, confirm: confirm}, nil
}

func (h *PaymentWebhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, "invalid payment body", status)
		return
	}
	notice, err := decodeNotification(raw, r.Header, h.secret)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errInvalidSignature) {
			status = http.StatusForbidden
		}
		http.Error(w, "invalid payment notification", status)
		return
	}
	if _, err := h.payments.Verify(r.Context(), notice.PaymentID, model.BookingID(notice.Reference), notice.amount, notice.Currency); err != nil {
		status := http.StatusServiceUnavailable
		switch {
		case errors.Is(err, model.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, ports.ErrPaymentMismatch):
			status = http.StatusBadRequest
		default:
			slog.ErrorContext(r.Context(), "verify payment webhook", "payment_id", notice.PaymentID, "error", err)
		}
		http.Error(w, "payment verification failed", status)
		return
	}
	_, _, err = h.confirm.Execute(r.Context(), booking.ConfirmPaymentInput{BookingID: model.BookingID(notice.Reference), MessageID: notice.PaymentID})
	if err != nil && !errors.Is(err, ports.ErrAlreadyProcessed) && !errors.Is(err, model.ErrBookingAlreadyPaid) {
		slog.ErrorContext(r.Context(), "confirm payment webhook", "payment_id", notice.PaymentID, "error", err)
		http.Error(w, "payment confirmation failed", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

type paymentNotification struct {
	PaymentID uuid.UUID   `json:"payment_id"`
	Reference uuid.UUID   `json:"reference"`
	Amount    json.Number `json:"amount"`
	Currency  string      `json:"currency"`
	Status    string      `json:"status"`
	amount    model.Money
}

func decodeNotification(raw []byte, headers http.Header, secret string) (paymentNotification, error) {
	var notice paymentNotification
	payload, err := canonicalJSON(raw)
	if err != nil {
		return notice, fmt.Errorf("%w: %w", errInvalidWebhook, err)
	}
	signature, err := hex.DecodeString(headers.Get("X-Signature"))
	if err != nil {
		return notice, errInvalidSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return notice, errInvalidSignature
	}
	if err := json.Unmarshal(raw, &notice); err != nil {
		return notice, fmt.Errorf("%w: %w", errInvalidWebhook, err)
	}
	headerID, err := uuid.Parse(headers.Get("X-Payment-ID"))
	if err != nil || notice.PaymentID == uuid.Nil || headerID != notice.PaymentID || notice.Reference == uuid.Nil || notice.Status != "paid" {
		return notice, errInvalidWebhook
	}
	notice.amount, err = parseAmount(notice.Amount)
	return notice, err
}

func parseAmount(number json.Number) (model.Money, error) {
	value := number.String()
	// Bound both the mantissa and exponent before allocating big integers.
	if len(value) == 0 || len(value) > 64 || !json.Valid([]byte(value)) {
		return 0, errInvalidWebhook
	}
	if index := strings.IndexAny(value, "eE"); index >= 0 {
		exponent, err := strconv.ParseInt(value[index+1:], 10, 16)
		if err != nil || exponent < -64 || exponent > 64 {
			return 0, errInvalidWebhook
		}
	}
	amount, ok := new(big.Rat).SetString(value)
	if !ok || amount.Sign() <= 0 || !amount.IsInt() || !amount.Num().IsInt64() {
		return 0, errInvalidWebhook
	}
	return model.Money(amount.Num().Int64()), nil
}

// AcquireMock signs a flat scalar object using Python json.dumps(sort_keys=True).
// Keep numeric lexemes from the wire and reproduce ensure_ascii/HTML escaping;
// signing Go's default JSON encoding would produce a different HMAC.
func canonicalJSON(raw []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errInvalidWebhook
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		var value any
		decoder := json.NewDecoder(bytes.NewReader(fields[key]))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		switch value.(type) {
		case nil, string, bool, json.Number:
		default:
			return nil, errors.New("provider notification fields must be scalar JSON values")
		}
		encodedKey, err := marshalASCII(key)
		if err != nil {
			return nil, err
		}
		encodedValue, err := marshalASCII(value)
		if err != nil {
			return nil, err
		}
		parts = append(parts, encodedKey+": "+encodedValue)
	}
	return []byte("{" + strings.Join(parts, ", ") + "}"), nil
}

func marshalASCII(value any) (string, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	var result strings.Builder
	for _, character := range strings.TrimSuffix(encoded.String(), "\n") {
		if character < 0x7f {
			result.WriteRune(character)
			continue
		}
		if character <= 0xffff {
			_, _ = fmt.Fprintf(&result, `\u%04x`, character)
			continue
		}
		high, low := utf16.EncodeRune(character)
		_, _ = fmt.Fprintf(&result, `\u%04x\u%04x`, high, low)
	}
	return result.String(), nil
}

var _ http.Handler = (*PaymentWebhook)(nil)

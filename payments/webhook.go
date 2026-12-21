package payments

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"uuid"
)

const maxWebhookBytes = 64 << 10

var (
	// ErrInvalidSignature means the webhook failed provider authentication.
	ErrInvalidSignature = errors.New("invalid payment signature")
	// ErrInvalidWebhook means the request is not a valid paid notification.
	ErrInvalidWebhook = errors.New("invalid payment notification")
)

// PaidPayment contains the signed identity and amount of a completed payment.
// Currency is empty when the provider uses its configured currency.
type PaidPayment struct {
	PaymentID uuid.UUID
	BookingID uuid.UUID
	Amount    int64
	Currency  string
}

// ReadPaidWebhook reads and authenticates a paid AcquireMock callback.
// The caller must match the result against its stored invoice before applying it.
func ReadPaidWebhook(r *http.Request, secret string) (PaidPayment, error) {
	if r.Method != http.MethodPost || r.Body == nil || secret == "" {
		return PaidPayment{}, ErrInvalidWebhook
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBytes+1))
	if err != nil {
		return PaidPayment{}, fmt.Errorf("%w: read body: %w", ErrInvalidWebhook, err)
	}
	if len(raw) > maxWebhookBytes {
		return PaidPayment{}, fmt.Errorf("%w: body exceeds size limit", ErrInvalidWebhook)
	}
	return decodeNotification(raw, r.Header, secret)
}

type paymentNotification struct {
	PaymentID uuid.UUID   `json:"payment_id"`
	Reference uuid.UUID   `json:"reference"`
	Amount    json.Number `json:"amount"`
	Currency  string      `json:"currency"`
	Status    string      `json:"status"`
}

func decodeNotification(raw []byte, headers http.Header, secret string) (PaidPayment, error) {
	var notice paymentNotification
	payload, err := canonicalJSON(raw)
	if err != nil {
		return PaidPayment{}, fmt.Errorf("%w: %w", ErrInvalidWebhook, err)
	}
	signature, err := hex.DecodeString(headers.Get("X-Signature"))
	if err != nil {
		return PaidPayment{}, ErrInvalidSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return PaidPayment{}, ErrInvalidSignature
	}
	if err := json.Unmarshal(raw, &notice); err != nil {
		return PaidPayment{}, fmt.Errorf("%w: %w", ErrInvalidWebhook, err)
	}
	headerID, err := uuid.Parse(headers.Get("X-Payment-ID"))
	if err != nil || notice.PaymentID == uuid.Nil() || headerID != notice.PaymentID || notice.Reference == uuid.Nil() || notice.Status != "paid" {
		return PaidPayment{}, ErrInvalidWebhook
	}
	amount, err := parseAmount(notice.Amount)
	if err != nil {
		return PaidPayment{}, err
	}
	return PaidPayment{PaymentID: notice.PaymentID, BookingID: notice.Reference, Amount: amount, Currency: notice.Currency}, nil
}

func parseAmount(number json.Number) (int64, error) {
	value := number.String()
	// Bound both the mantissa and exponent before allocating big integers.
	if len(value) == 0 || len(value) > 64 || !json.Valid([]byte(value)) {
		return 0, ErrInvalidWebhook
	}
	if index := strings.IndexAny(value, "eE"); index >= 0 {
		exponent, err := strconv.ParseInt(value[index+1:], 10, 16)
		if err != nil || exponent < -64 || exponent > 64 {
			return 0, ErrInvalidWebhook
		}
	}
	amount, ok := new(big.Rat).SetString(value)
	if !ok || amount.Sign() <= 0 || !amount.IsInt() || !amount.Num().IsInt64() {
		return 0, ErrInvalidWebhook
	}
	if amount.Num().Int64() > maxExactProviderAmount {
		return 0, ErrInvalidWebhook
	}
	return amount.Num().Int64(), nil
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
		return nil, ErrInvalidWebhook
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

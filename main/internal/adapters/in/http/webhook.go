package httpadapter

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"io"
	"math/big"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	model "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type paymentWebhook struct {
	PaymentID string      `json:"payment_id"`
	Reference string      `json:"reference"`
	Amount    json.Number `json:"amount"`
	Status    string      `json:"status"`
	Timestamp string      `json:"timestamp"`
	Currency  string      `json:"currency"`
	RefundID  string      `json:"refund_id"`
}

func pythonCanonical(raw []byte) ([]byte, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, payload[key]); err != nil {
			return nil, err
		}
		parts = append(parts, string(encodedKey)+": "+compact.String())
	}
	return []byte("{" + strings.Join(parts, ", ") + "}"), nil
}

func webhookSignature(raw []byte, secret string) (string, error) {
	canonical, err := pythonCanonical(raw)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(canonical)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, 400, "invalid webhook body")
		return
	}
	expected, err := webhookSignature(raw, s.cfg.WebhookSecret)
	if err != nil || s.cfg.WebhookSecret == "" || !hmac.Equal([]byte(expected), []byte(strings.TrimSpace(r.Header.Get("X-Signature")))) {
		writeError(w, 403, "invalid payment signature")
		return
	}
	var event paymentWebhook
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err = d.Decode(&event); err != nil {
		writeError(w, 400, "invalid payment event")
		return
	}
	pid, err := uuid.Parse(event.PaymentID)
	header, he := uuid.Parse(r.Header.Get("X-Payment-ID"))
	bid, be := uuid.Parse(event.Reference)
	if err != nil || he != nil || be != nil || header != pid {
		writeError(w, 400, "invalid payment identity")
		return
	}
	// Exact decimal conversion. No float equality or rounding of money.
	amount, ok := new(big.Rat).SetString(event.Amount.String())
	if !ok || !amount.IsInt() || !amount.Num().IsInt64() {
		writeError(w, 400, "invalid payment amount")
		return
	}
	err = s.uc.Payments.Notice(r.Context(), ports.PaymentNotice{PaymentID: pid, BookingID: bid, Amount: model.Money(amount.Num().Int64()), Currency: event.Currency, Status: event.Status, RefundID: event.RefundID})
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"received": true})
}

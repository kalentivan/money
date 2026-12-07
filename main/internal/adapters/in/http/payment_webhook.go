package httpadapter

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/payment"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

// PaymentWebhook can be mounted on the host application's existing router.
// Confirmation/issuance remains in the original use case and its transactional
// BookingRepository + Inbox; the handler contains no booking SQL or transitions.
type PaymentWebhook struct {
	Secret   string
	Payments *payment.Service
	Confirm  *booking.ConfirmPaymentUseCase
}

func (h *PaymentWebhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
	if e != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	signed, e := canonical(raw)
	if e != nil || h.Secret == "" {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	mac := hmac.New(sha256.New, []byte(h.Secret))
	_, _ = mac.Write(signed)
	signature, e := hex.DecodeString(r.Header.Get("X-Signature"))
	if e != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	var n struct {
		PaymentID uuid.UUID   `json:"payment_id"`
		Reference uuid.UUID   `json:"reference"`
		Amount    json.Number `json:"amount"`
		Currency  string      `json:"currency"`
		Status    string      `json:"status"`
	}
	if e = json.Unmarshal(raw, &n); e != nil || n.Status != "paid" || n.PaymentID == uuid.Nil || n.Reference == uuid.Nil {
		http.Error(w, "invalid payment", http.StatusBadRequest)
		return
	}
	header, e := uuid.Parse(r.Header.Get("X-Payment-ID"))
	if e != nil || header != n.PaymentID {
		http.Error(w, "payment ID mismatch", http.StatusBadRequest)
		return
	}
	amount, ok := new(big.Rat).SetString(n.Amount.String())
	if !ok || !amount.IsInt() || !amount.Num().IsInt64() {
		http.Error(w, "invalid amount", http.StatusBadRequest)
		return
	}
	_, e = h.Payments.Verify(r.Context(), n.PaymentID, model.BookingID(n.Reference), model.Money(amount.Num().Int64()), n.Currency)
	if e != nil {
		status := 503
		if errors.Is(e, model.ErrNotFound) {
			status = 404
		}
		if errors.Is(e, ports.ErrPaymentMismatch) {
			status = 400
		}
		http.Error(w, "payment verification failed", status)
		return
	}
	_, _, e = h.Confirm.Execute(r.Context(), booking.ConfirmPaymentInput{BookingID: model.BookingID(n.Reference), MessageID: n.PaymentID})
	if e != nil && !errors.Is(e, ports.ErrAlreadyProcessed) && !errors.Is(e, model.ErrBookingAlreadyPaid) {
		http.Error(w, "payment confirmation failed", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// AcquireMock signs Python json.dumps(sort_keys=True): scalar values, spaced
// separators and sorted keys. Its payment fields are ASCII IDs/numbers/statuses.
func canonical(raw []byte) ([]byte, error) {
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(raw, &fields); e != nil {
		return nil, e
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		key, _ := json.Marshal(k)
		var value bytes.Buffer
		if e := json.Compact(&value, fields[k]); e != nil {
			return nil, e
		}
		parts = append(parts, string(key)+": "+value.String())
	}
	return []byte("{" + strings.Join(parts, ", ") + "}"), nil
}

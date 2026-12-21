package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"
)

func TestReadPaidWebhook(t *testing.T) {
	const (
		secret           = "test-webhook-secret"
		paymentID        = "194fcc7f-c59d-4c54-aa7c-575042bd8cdf"
		bookingID        = "9ee199a1-6ded-479e-a23d-28460a65da58"
		body             = `{"status":"paid","reference":"` + bookingID + `","payment_id":"` + paymentID + `","amount":1500.0}`
		providerEncoding = `{"amount": 1500.0, "payment_id": "` + paymentID + `", "reference": "` + bookingID + `", "status": "paid"}`
	)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(providerEncoding))
	signature := hex.EncodeToString(mac.Sum(nil))
	for _, tt := range []struct {
		name, json, signature, id string
		wantErr                   error
	}{
		{"paid", body, signature, paymentID, nil},
		{"bad signature", body, "00", paymentID, ErrInvalidSignature},
		{"changed amount", strings.Replace(body, "1500.0", "2500.0", 1), signature, paymentID, ErrInvalidSignature},
		{"wrong payment header", body, signature, bookingID, ErrInvalidWebhook},
		{"oversized body", strings.Repeat("a", maxWebhookBytes+1), signature, paymentID, ErrInvalidWebhook},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(tt.json))
			req.Header.Set("X-Signature", tt.signature)
			req.Header.Set("X-Payment-ID", tt.id)
			paid, err := ReadPaidWebhook(req, secret)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error=%v, want %v", err, tt.wantErr)
			}
			if err == nil && (paid.PaymentID != uuid.MustParse(paymentID) || paid.BookingID != uuid.MustParse(bookingID) || paid.Amount != 1500 || paid.Currency != "") {
				t.Fatalf("unexpected callback: %+v", paid)
			}
		})
	}
}

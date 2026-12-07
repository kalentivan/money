package httpadapter

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPythonCanonicalAndSignature(t *testing.T) {
	raw := []byte(`{"status":"paid","amount":1500.0,"reference":"BOOKING-1","payment_id":"PAYMENT-1"}`)
	canonical, err := pythonCanonical(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"amount": 1500.0, "payment_id": "PAYMENT-1", "reference": "BOOKING-1", "status": "paid"}`
	if string(canonical) != want {
		t.Fatalf("canonical JSON = %s, want %s", canonical, want)
	}
	signature, err := webhookSignature(raw, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("test-secret"))
	_, _ = mac.Write([]byte(want))
	if signature != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature does not match the canonical payload")
	}
	tampered := []byte(`{"status":"paid","amount":1501.0,"reference":"BOOKING-1","payment_id":"PAYMENT-1"}`)
	tamperedSignature, err := webhookSignature(tampered, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	if hmac.Equal([]byte(signature), []byte(tamperedSignature)) {
		t.Fatal("tampering produced the same signature")
	}
}

func TestCanonicalGatewayURLUsesPublicOrigin(t *testing.T) {
	internal := "http://payment-mock:8000/checkout/97d7e353-675c-48bf-a192-9b6d0a9acff9"
	got, err := canonicalGatewayURL(internal, "https://pay.example")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://pay.example/checkout/97d7e353-675c-48bf-a192-9b6d0a9acff9"
	if got != want {
		t.Fatalf("checkout URL = %q, want %q", got, want)
	}
	parsed, err := url.Parse(got)
	if err != nil || parsed.Host != "pay.example" {
		t.Fatal("gateway-controlled host escaped into the redirect URL")
	}
}

func TestCanonicalGatewayURLRejectsUnexpectedPath(t *testing.T) {
	if _, err := canonicalGatewayURL("http://payment-mock:8000/admin", "http://localhost:8000"); err == nil {
		t.Fatal("unexpected gateway path was accepted")
	}
}

func TestPaymentAndBookingEndpointsRequireSession(t *testing.T) {
	server := NewServer(nil, Config{DemoAuthEnabled: true})
	for _, path := range []string{"/api/bookings", "/api/bookings/97d7e353-675c-48bf-a192-9b6d0a9acff9/payment"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		response := httptest.NewRecorder()
		server.Routes().ServeHTTP(response, req)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s got %d, want %d", path, response.Code, http.StatusUnauthorized)
		}
	}
}

func TestWebhookRejectsMissingSignatureBeforeDatabaseAccess(t *testing.T) {
	server := NewServer(nil, Config{WebhookSecret: "test-secret"})
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(`{"status":"paid"}`))
	response := httptest.NewRecorder()
	server.Routes().ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("webhook got %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestBookingRejectsClientAmount(t *testing.T) {
	server := NewServer(nil, Config{TrustUserHeader: true})
	req := httptest.NewRequest(http.MethodPost, "/api/bookings", strings.NewReader(`{"event_id":"40000000-0000-4000-8000-000000000001","seat_ids":[],"amount":1}`))
	req.Header.Set("X-User-Id", "20000000-0000-4000-8000-000000000001")
	res := httptest.NewRecorder()
	server.Routes().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("client supplied price accepted: %d", res.Code)
	}
}
func TestInvalidUserHeaderCannotAuthenticate(t *testing.T) {
	server := NewServer(nil, Config{TrustUserHeader: true})
	req := httptest.NewRequest(http.MethodGet, "/api/bookings", nil)
	req.Header.Set("X-User-Id", "invalid")
	res := httptest.NewRecorder()
	server.Routes().ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", res.Code)
	}
}

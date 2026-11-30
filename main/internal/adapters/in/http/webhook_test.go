package httpadapter

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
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

package acquiremock

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func testConfig(baseURL string) Config {
	return Config{BaseURL: baseURL, PublicURL: "https://pay.example", WebhookURL: "http://app/webhook", ReturnURL: "http://app/return"}
}
func testInvoice() ports.Invoice {
	return ports.Invoice{BookingID: model.NewBookingID(), Amount: 1500, Currency: "RUB"}
}

func TestCreateInvoiceUsesUpstreamContract(t *testing.T) {
	paymentID := uuid.New()
	invoice := testInvoice()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/create-invoice" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected provider request")
		}
		var body struct {
			Amount    int64  `json:"amount"`
			Reference string `json:"reference"`
			Webhook   string `json:"webhookUrl"`
			Redirect  string `json:"redirectUrl"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Amount != 1500 || body.Reference != uuid.UUID(invoice.BookingID).String() || body.Webhook != "http://app/webhook" || body.Redirect != "http://app/return" {
			t.Errorf("incorrect invoice request: %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"pageUrl": "http://untrusted-internal-host/checkout/" + paymentID.String()})
	}))
	defer provider.Close()
	client, err := NewClient(testConfig(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateInvoice(context.Background(), invoice)
	if err != nil || got.PaymentID != paymentID || got.PageURL != "https://pay.example/checkout/"+paymentID.String() || got.Amount != invoice.Amount {
		t.Fatalf("invoice=%+v error=%v", got, err)
	}
}

func TestNewClientValidatesConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*Config)
	}{
		{"empty base", func(c *Config) { c.BaseURL = "" }},
		{"invalid public URL", func(c *Config) { c.PublicURL = "https://" }},
		{"unsupported scheme", func(c *Config) { c.BaseURL = "file:///tmp/provider" }},
		{"userinfo", func(c *Config) { c.PublicURL = "https://user:password@provider" }},
		{"endpoint query", func(c *Config) { c.BaseURL = "http://provider?token=secret" }},
		{"invalid webhook", func(c *Config) { c.WebhookURL = "/relative" }},
		{"invalid return", func(c *Config) { c.ReturnURL = "bad://provider" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig("http://provider")
			tt.change(&cfg)
			if _, err := NewClient(cfg); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestCreateInvoiceRejectsProviderResponses(t *testing.T) {
	for _, tt := range []struct{ name, body string }{
		{"wrong path", `{"pageUrl":"https://provider/admin"}`},
		{"invalid ID", `{"pageUrl":"https://provider/checkout/not-a-uuid"}`},
		{"malformed JSON", `{`},
		{"extra JSON value", `{"pageUrl":"/checkout/20000000-0000-4000-8000-000000000001"}{}`},
		{"oversized response", strings.Repeat("x", maxResponseBytes+1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tt.body)) }))
			defer provider.Close()
			client, err := NewClient(testConfig(provider.URL))
			if err != nil {
				t.Fatal(err)
			}
			invoice, err := client.CreateInvoice(context.Background(), testInvoice())
			if err == nil || invoice.PaymentID != uuid.Nil {
				t.Fatalf("invalid response accepted: %+v %v", invoice, err)
			}
		})
	}
}

func TestDefaultClientDoesNotFollowCreationRedirects(t *testing.T) {
	var redirected atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/create-invoice" {
			redirected.Store(true)
			return
		}
		http.Redirect(w, r, "/another-endpoint", http.StatusTemporaryRedirect)
	}))
	defer provider.Close()
	client, err := NewClient(testConfig(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateInvoice(context.Background(), testInvoice())
	var statusErr *HTTPError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusTemporaryRedirect || redirected.Load() {
		t.Fatalf("creation redirect followed or status lost: %v", err)
	}
}

func TestCreateInvoiceValidatesAmountBeforeRequest(t *testing.T) {
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer provider.Close()
	client, err := NewClient(testConfig(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	for _, amount := range []model.Money{0, -1, maxExactProviderAmount + 1} {
		invoice := testInvoice()
		invoice.Amount = amount
		if _, err := client.CreateInvoice(context.Background(), invoice); !errors.Is(err, ports.ErrPaymentMismatch) {
			t.Fatalf("invalid amount accepted: %d %v", amount, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid amount reached provider")
	}
}

func TestCreateInvoicePropagatesCancellation(t *testing.T) {
	client, err := NewClient(testConfig("http://127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.CreateInvoice(ctx, testInvoice())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("context cancellation lost: %v", err)
	}
}

package acquiremock

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"uuid"

	chimw "github.com/go-chi/chi/v5/middleware"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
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
			if err == nil || invoice.PaymentID != uuid.Nil() {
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

func TestCreateInvoicePropagatesTraceAndCorrelationID(t *testing.T) {
	previous := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })
	tracer := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = tracer.Shutdown(context.Background()) })
	ctx, parent := tracer.Tracer("payment-test").Start(context.Background(), "incoming")
	defer parent.End()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Correlation-ID"); got != "request-123" {
			t.Errorf("correlation ID=%q", got)
		}
		remote := propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier(r.Header))
		span := trace.SpanContextFromContext(remote)
		if !span.IsValid() || span.TraceID() != parent.SpanContext().TraceID() || span.SpanID() == parent.SpanContext().SpanID() {
			t.Errorf("expected an outbound child span, got traceparent %q", r.Header.Get("traceparent"))
		}
		_, _ = w.Write([]byte(`{"pageUrl":"/checkout/20000000-0000-4000-8000-000000000001"}`))
	}))
	defer provider.Close()
	client, err := NewClient(testConfig(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/pay", nil).WithContext(ctx)
	request.Header.Set(chimw.RequestIDHeader, "request-123")
	chimw.RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := client.CreateInvoice(r.Context(), testInvoice()); err != nil {
			t.Fatal(err)
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}

func TestCreateInvoiceClassifiesOnlyPreSendFailureAsRetryable(t *testing.T) {
	cfg := testConfig("http://provider.invalid")
	unavailable := errors.New("gateway offline")
	cfg.HTTPClient = &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, unavailable },
	}}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreateInvoice(context.Background(), testInvoice()); !errors.Is(err, ports.ErrInvoiceNotSent) || !errors.Is(err, unavailable) {
		t.Fatalf("pre-send failure lost: %v", err)
	}

	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer provider.Close()
	client, err = NewClient(testConfig(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.CreateInvoice(context.Background(), testInvoice())
	var statusErr *HTTPError
	if !errors.As(err, &statusErr) || errors.Is(err, ports.ErrInvoiceNotSent) || calls.Load() != 1 {
		t.Fatalf("HTTP failure must be uncertain and never retried by client: calls=%d error=%v", calls.Load(), err)
	}
}

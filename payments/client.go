// Package payments is the HTTP adapter for the AcquireMock payment gateway.
package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/go-resty/resty/v2"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxResponseBytes = 64 << 10
	// Upstream stores amount as a float: larger integers would lose precision.
	maxExactProviderAmount = 1<<53 - 1
)

// Config contains the URLs shared by all invoices created by this client.
type Config struct {
	BaseURL string
	// PublicURL is the checkout origin. If empty, checkout uses BaseURL.
	PublicURL  string
	WebhookURL string
	ReturnURL  string
}

// Client uses the external upstream API. It is safe to reuse across requests.
type Client struct {
	invoiceURL       string
	publicURL        *url.URL
	webhookURL       string
	returnURL        string
	httpClient       *resty.Client
	tracksConnection bool
}

// NewClient configures a reusable client with a ten-second request timeout.
func NewClient(cfg Config) (*Client, error) {
	baseURL, err := parseHTTPURL(cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("acquiremock base URL: %w", err)
	}
	publicURL := baseURL
	if cfg.PublicURL != "" {
		publicURL, err = parseHTTPURL(cfg.PublicURL)
		if err != nil {
			return nil, fmt.Errorf("acquiremock public URL: %w", err)
		}
	}
	for _, endpoint := range []*url.URL{baseURL, publicURL} {
		if endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return nil, errors.New("acquiremock endpoint URLs must not have a query or fragment")
		}
	}
	webhookURL, err := parseHTTPURL(cfg.WebhookURL)
	if err != nil {
		return nil, fmt.Errorf("acquiremock webhook URL: %w", err)
	}
	returnURL, err := parseHTTPURL(cfg.ReturnURL)
	if err != nil {
		return nil, fmt.Errorf("acquiremock return URL: %w", err)
	}

	transport := http.DefaultTransport
	_, tracksConnection := transport.(*http.Transport)
	baseClient := &http.Client{
		Timeout:       10 * time.Second,
		Transport:     otelhttp.NewTransport(transport),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	httpClient := resty.NewWithClient(baseClient).SetDoNotParseResponse(true)

	return &Client{
		invoiceURL:       baseURL.JoinPath("api", "create-invoice").String(),
		publicURL:        publicURL,
		webhookURL:       webhookURL.String(),
		returnURL:        returnURL.String(),
		httpClient:       httpClient,
		tracksConnection: tracksConnection,
	}, nil
}

func parseHTTPURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("absolute HTTP(S) URL without userinfo required")
	}
	return parsed, nil
}

// Invoice is the provider's identifier and the checkout URL to show the buyer.
type Invoice struct {
	PaymentID   uuid.UUID
	CheckoutURL string
}

var (
	// ErrInvalidInvoice means the booking ID or amount must be corrected.
	ErrInvalidInvoice = errors.New("invalid invoice input")
	// ErrInvoiceNotSent means a transport failure occurred before the request was sent.
	ErrInvoiceNotSent = errors.New("invoice request did not reach provider")
)

type correlationIDKey struct{}

// WithCorrelationID attaches the application's request identifier to an outbound call.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationIDKey{}, id)
}

type invoiceRequest struct {
	Amount      int64  `json:"amount"`
	Reference   string `json:"reference"`
	WebhookURL  string `json:"webhookUrl"`
	RedirectURL string `json:"redirectUrl"`
}

type invoiceResponse struct {
	PageURL string `json:"pageUrl"`
}

// HTTPError exposes the provider status without leaking its response body.
type HTTPError struct{ StatusCode int }

func (err *HTTPError) Error() string {
	return fmt.Sprintf("acquiremock: invoice HTTP %d", err.StatusCode)
}

// CreateInvoice asks AcquireMock to open a checkout for a booking and amount.
// A successful call creates a pending invoice. Payment is confirmed by a webhook.
func (c *Client) CreateInvoice(ctx context.Context, bookingID uuid.UUID, amount int64) (Invoice, error) {
	if bookingID == uuid.Nil() || amount <= 0 || amount > maxExactProviderAmount {
		return Invoice{}, ErrInvalidInvoice
	}
	correlationID, _ := ctx.Value(correlationIDKey{}).(string)
	if correlationID == "" {
		if span := trace.SpanContextFromContext(ctx); span.IsValid() {
			correlationID = span.TraceID().String()
		} else {
			correlationID = uuid.New().String()
		}
	}

	// The standard transport calls GotConn before it can send a request.
	var gotConn atomic.Bool
	if c.tracksConnection {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { gotConn.Store(true) },
		})
	}
	response, err := c.httpClient.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-Correlation-ID", correlationID).
		SetBody(invoiceRequest{
			Amount:      amount,
			Reference:   bookingID.String(),
			WebhookURL:  c.webhookURL,
			RedirectURL: c.returnURL,
		}).Post(c.invoiceURL)
	if err != nil {
		notSent := c.tracksConnection && !gotConn.Load() && (response == nil || response.RawResponse == nil)
		slog.WarnContext(ctx, "acquiremock invoice request failed", "correlation_id", correlationID, "request_not_sent", notSent)
		if notSent {
			return Invoice{}, fmt.Errorf("%w: create acquiremock invoice: %w", ErrInvoiceNotSent, err)
		}
		return Invoice{}, fmt.Errorf("create acquiremock invoice (outcome uncertain): %w", err)
	}
	body := response.RawBody()
	defer func() { _ = body.Close() }()
	slog.DebugContext(ctx, "acquiremock invoice response", "correlation_id", correlationID, "http_status", response.StatusCode())
	if response.StatusCode() < http.StatusOK || response.StatusCode() >= http.StatusMultipleChoices {
		return Invoice{}, &HTTPError{StatusCode: response.StatusCode()}
	}
	payload, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil {
		return Invoice{}, fmt.Errorf("read acquiremock invoice response: %w", err)
	}
	if len(payload) > maxResponseBytes {
		return Invoice{}, errors.New("acquiremock: invoice response exceeds size limit")
	}
	var result invoiceResponse
	if err := json.Unmarshal(payload, &result); err != nil {
		return Invoice{}, fmt.Errorf("decode acquiremock invoice response: %w", err)
	}
	checkoutURL, err := url.Parse(result.PageURL)
	if err != nil || checkoutURL.RawQuery != "" || checkoutURL.Fragment != "" {
		return Invoice{}, errors.New("acquiremock: invalid checkout URL")
	}
	rawID, ok := strings.CutPrefix(checkoutURL.Path, "/checkout/")
	paymentID, err := uuid.Parse(rawID)
	if !ok || err != nil || paymentID == uuid.Nil() {
		return Invoice{}, errors.New("acquiremock: invalid payment ID in checkout URL")
	}
	return Invoice{
		PaymentID:   paymentID,
		CheckoutURL: c.publicURL.JoinPath("checkout", paymentID.String()).String(),
	}, nil
}

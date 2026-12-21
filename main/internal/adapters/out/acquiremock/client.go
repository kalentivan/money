package acquiremock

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

	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-resty/resty/v2"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxResponseBytes = 64 << 10
	// Upstream stores amount as a float: larger integers would lose precision.
	maxExactProviderAmount = 1<<53 - 1
)

type Config struct {
	BaseURL    string
	PublicURL  string
	WebhookURL string
	ReturnURL  string
	// HTTPClient is optional. Its transport and timeout can be supplied by the caller.
	HTTPClient *http.Client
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

func NewClient(cfg Config) (*Client, error) {
	baseURL, err := parseHTTPURL(cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("acquiremock base URL: %w", err)
	}
	publicURL, err := parseHTTPURL(cfg.PublicURL)
	if err != nil {
		return nil, fmt.Errorf("acquiremock public URL: %w", err)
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

	var baseClient http.Client
	if cfg.HTTPClient != nil {
		baseClient = *cfg.HTTPClient
	}
	if baseClient.Timeout <= 0 {
		baseClient.Timeout = 10 * time.Second
	}
	baseClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	transport := baseClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	_, tracksConnection := transport.(*http.Transport)
	baseClient.Transport = otelhttp.NewTransport(transport)
	httpClient := resty.NewWithClient(&baseClient).SetDoNotParseResponse(true)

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

type invoiceRequest struct {
	Amount      model.Money `json:"amount"`
	Reference   string      `json:"reference"`
	WebhookURL  string      `json:"webhookUrl"`
	RedirectURL string      `json:"redirectUrl"`
}

type invoiceResponse struct {
	PageURL string `json:"pageUrl"`
}

// HTTPError exposes the provider status without leaking its response body.
type HTTPError struct{ StatusCode int }

func (err *HTTPError) Error() string {
	return fmt.Sprintf("acquiremock: invoice HTTP %d", err.StatusCode)
}

func (c *Client) CreateInvoice(ctx context.Context, invoice ports.Invoice) (ports.Invoice, error) {
	if invoice.BookingID == (model.BookingID{}) || invoice.Amount <= 0 || invoice.Amount > maxExactProviderAmount {
		return invoice, fmt.Errorf("%w: invalid provider reference or amount: %w", ports.ErrInvoiceNotSent, ports.ErrPaymentMismatch)
	}
	correlationID := chimw.GetReqID(ctx)
	if correlationID == "" {
		if span := trace.SpanContextFromContext(ctx); span.IsValid() {
			correlationID = span.TraceID().String()
		} else {
			correlationID = uuid.New().String()
		}
	}

	// Only net/http.Transport guarantees this callback before writing an HTTP request.
	// Requests with a custom transport are conservatively treated as uncertain.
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
			Amount:      invoice.Amount,
			Reference:   uuid.UUID(invoice.BookingID).String(),
			WebhookURL:  c.webhookURL,
			RedirectURL: c.returnURL,
		}).Post(c.invoiceURL)
	if err != nil {
		notSent := c.tracksConnection && !gotConn.Load() && (response == nil || response.RawResponse == nil)
		slog.WarnContext(ctx, "acquiremock invoice request failed", "correlation_id", correlationID, "request_not_sent", notSent)
		if notSent {
			return invoice, fmt.Errorf("%w: create acquiremock invoice: %w", ports.ErrInvoiceNotSent, err)
		}
		return invoice, fmt.Errorf("create acquiremock invoice (outcome uncertain): %w", err)
	}
	body := response.RawBody()
	defer func() { _ = body.Close() }()
	slog.DebugContext(ctx, "acquiremock invoice response", "correlation_id", correlationID, "http_status", response.StatusCode())
	if response.StatusCode() < http.StatusOK || response.StatusCode() >= http.StatusMultipleChoices {
		return invoice, &HTTPError{StatusCode: response.StatusCode()}
	}
	payload, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil {
		return invoice, fmt.Errorf("read acquiremock invoice response: %w", err)
	}
	if len(payload) > maxResponseBytes {
		return invoice, errors.New("acquiremock: invoice response exceeds size limit")
	}
	var result invoiceResponse
	if err := json.Unmarshal(payload, &result); err != nil {
		return invoice, fmt.Errorf("decode acquiremock invoice response: %w", err)
	}
	checkoutURL, err := url.Parse(result.PageURL)
	if err != nil || checkoutURL.RawQuery != "" || checkoutURL.Fragment != "" {
		return invoice, fmt.Errorf("invalid provider checkout URL: %w", ports.ErrPaymentMismatch)
	}
	rawID, ok := strings.CutPrefix(checkoutURL.Path, "/checkout/")
	paymentID, err := uuid.Parse(rawID)
	if !ok || err != nil || paymentID == uuid.Nil() {
		return invoice, fmt.Errorf("invalid provider payment ID: %w", ports.ErrPaymentMismatch)
	}
	invoice.PaymentID = paymentID
	invoice.PageURL = c.publicURL.JoinPath("checkout", paymentID.String()).String()
	return invoice, nil
}

var _ ports.InvoiceGateway = (*Client)(nil)

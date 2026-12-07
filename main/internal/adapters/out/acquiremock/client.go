package acquiremock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client uses the external upstream AcquireMock API, not a bundled mock server.
type Client struct {
	BaseURL, PublicURL, WebhookURL, ReturnURL string
	HTTP                                      *http.Client
}

func (c *Client) CreateInvoice(ctx context.Context, i ports.Invoice) (ports.Invoice, error) {
	body, e := json.Marshal(map[string]any{"amount": i.Amount, "reference": uuid.UUID(i.BookingID).String(), "webhookUrl": c.WebhookURL, "redirectUrl": c.ReturnURL})
	if e != nil {
		return i, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/api/create-invoice", bytes.NewReader(body))
	if e != nil {
		return i, e
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, e := client.Do(req)
	if e != nil {
		return i, fmt.Errorf("create AcquireMock invoice (outcome uncertain): %w", e)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return i, fmt.Errorf("AcquireMock invoice HTTP %d", resp.StatusCode)
	}
	var out struct {
		URL string `json:"pageUrl"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&out); e != nil {
		return i, e
	}
	u, e := url.Parse(out.URL)
	if e != nil || u == nil || !strings.HasPrefix(u.Path, "/checkout/") || u.RawQuery != "" || u.Fragment != "" {
		return i, ports.ErrPaymentMismatch
	}
	id, e := uuid.Parse(strings.TrimPrefix(u.Path, "/checkout/"))
	if e != nil || id == uuid.Nil {
		return i, ports.ErrPaymentMismatch
	}
	public, e := url.Parse(c.PublicURL)
	if e != nil || public == nil || public.Host == "" || (public.Scheme != "http" && public.Scheme != "https") {
		return i, fmt.Errorf("invalid public AcquireMock URL")
	}
	public.Path = "/checkout/" + id.String()
	public.RawQuery = ""
	public.Fragment = ""
	i.PaymentID = id
	i.PageURL = public.String()
	return i, nil
}

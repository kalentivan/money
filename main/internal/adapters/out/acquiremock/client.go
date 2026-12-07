package acquiremock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL, PublicURL, AppURL, WebhookURL, Token string
	HTTP                                          *http.Client
}

func New(base, public, app, webhook, token string) *Client {
	return &Client{base, public, app, webhook, token, &http.Client{Timeout: 10 * time.Second}}
}
func (c *Client) request(ctx context.Context, method, path string, body any, out any) error {
	var data []byte
	var e error
	if body != nil {
		data, e = json.Marshal(body)
		if e != nil {
			return e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(data))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, e := c.HTTP.Do(req)
	if e != nil {
		return e
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("AcquireMock %s returned %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(out)
}

type invoice struct {
	Reference string    `json:"reference"`
	ID        uuid.UUID `json:"id"`
	Amount    int64     `json:"amount"`
	Currency  string    `json:"currency"`
	Status    string    `json:"status"`
	RefundID  string    `json:"refund_id"`
}

func (c *Client) Create(ctx context.Context, p ports.Payment) (ports.GatewayInvoice, error) {
	var i invoice
	e := c.request(ctx, "POST", "/integration/invoices", map[string]any{"reference": p.BookingID.String(), "amount": p.Amount, "currency": p.Currency, "webhook_url": c.WebhookURL, "redirect_url": c.AppURL + "/?booking_id=" + p.BookingID.String()}, &i)
	if e != nil {
		return ports.GatewayInvoice{}, e
	}
	base, e := url.Parse(c.PublicURL)
	if e != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return ports.GatewayInvoice{}, fmt.Errorf("invalid public gateway URL")
	}
	base.Path = "/checkout/" + i.ID.String()
	base.RawQuery = ""
	base.Fragment = ""
	return ports.GatewayInvoice{Reference: i.Reference, ID: i.ID, Amount: p.Amount, Currency: i.Currency, PageURL: base.String(), Status: i.Status}, checkInvoice(i, p)
}
func checkInvoice(i invoice, p ports.Payment) error {
	if i.Reference != p.BookingID.String() || i.ID == uuid.Nil || i.Amount != int64(p.Amount) || i.Currency != p.Currency {
		return ports.ErrPaymentMismatch
	}
	return nil
}
func (c *Client) Refund(ctx context.Context, p ports.Payment) (string, error) {
	var i invoice
	e := c.request(ctx, "POST", "/integration/payments/"+p.ExternalID.String()+"/refund", map[string]any{"amount": p.Amount, "currency": p.Currency}, &i)
	if e != nil {
		return "", e
	}
	if e = checkInvoice(i, p); e != nil {
		return "", e
	}
	if i.ID != p.ExternalID || i.Status != "refunded" || i.RefundID == "" {
		return "", ports.ErrPaymentMismatch
	}
	return i.RefundID, nil
}
func (c *Client) Get(ctx context.Context, id uuid.UUID) (ports.GatewayInvoice, error) {
	var i invoice
	e := c.request(ctx, "GET", "/integration/payments/"+id.String(), nil, &i)
	return ports.GatewayInvoice{Reference: i.Reference, ID: i.ID, Amount: model.Money(i.Amount), Currency: i.Currency, Status: i.Status, RefundID: i.RefundID}, e
}

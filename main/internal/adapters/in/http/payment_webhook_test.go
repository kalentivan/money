package httpadapter

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	client "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/acquiremock"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/payment"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type repo struct {
	ports.BookingRepository
	b         *model.Booking
	saved     int
	processed bool
}

func (r *repo) GetByID(context.Context, model.BookingID) (*model.Booking, error) { return r.b, nil }
func (r *repo) IsProcessed(context.Context, ports.InboxMessage) (bool, error) {
	return r.processed, nil
}
func (r *repo) SavePaymentResultWithOutbox(_ context.Context, m ports.InboxMessage, b *model.Booking, tickets []*model.Ticket, o *ports.Outbox) error {
	if !m.IsValid() || len(tickets) != 1 || o.EventType != ports.OutboxBookingPayConfirmed {
		panic("invalid confirmation")
	}
	r.saved++
	r.processed = true
	return nil
}

type invoiceRepo struct {
	ports.InvoiceRepository
	i ports.Invoice
}

func (r invoiceRepo) GetByPayment(context.Context, uuid.UUID) (ports.Invoice, error) { return r.i, nil }
func TestUpstreamClientAndSignedConfirmation(t *testing.T) {
	event := model.NewEventID()
	seat := model.Seat{ID: model.NewSeatID(), EventID: event, Status: model.SeatStatusFree, Price: 1500}
	b, e := model.NewBooking(model.NewUserID(), event, []model.Seat{seat}, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	r := &repo{b: b}
	pid := uuid.New()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "POST" || req.URL.Path != "/api/create-invoice" {
			t.Error("wrong provider endpoint")
		}
		var body map[string]any
		if e := json.NewDecoder(req.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		if body["amount"] != float64(1500) || body["reference"] != uuid.UUID(b.ID).String() {
			t.Error("wrong server invoice")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"pageUrl": "http://internal-provider/checkout/" + pid.String()})
	}))
	defer provider.Close()
	c := &client.Client{BaseURL: provider.URL, PublicURL: "https://pay.example", WebhookURL: "http://app/webhook", ReturnURL: "http://app/return"}
	inv, e := c.CreateInvoice(context.Background(), ports.Invoice{BookingID: b.ID, Amount: 1500, Currency: "RUB"})
	if e != nil || inv.PaymentID != pid || inv.PageURL != "https://pay.example/checkout/"+pid.String() {
		t.Fatalf("invoice=%+v error=%v", inv, e)
	}
	svc := &payment.Service{Bookings: r, Invoices: invoiceRepo{i: inv}, Currency: "RUB"}
	h := &PaymentWebhook{Secret: "test-secret", Payments: svc, Confirm: booking.NewConfirmPaymentUseCase(r, r)}
	raw := fmt.Sprintf(`{"amount": 1500.0, "payment_id": "%s", "reference": "%s", "status": "paid"}`, pid, uuid.UUID(b.ID))
	mac := hmac.New(sha256.New, []byte(h.Secret))
	_, _ = mac.Write([]byte(raw))
	signature := hex.EncodeToString(mac.Sum(nil))
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/webhook", strings.NewReader(raw))
		req.Header.Set("X-Signature", signature)
		req.Header.Set("X-Payment-ID", pid.String())
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("callback=%d %s", res.Code, res.Body.String())
		}
	}
	if r.saved != 1 {
		t.Fatalf("confirmation saves=%d", r.saved)
	}
	req := httptest.NewRequest("POST", "/webhook", strings.NewReader(strings.Replace(raw, "1500.0", "1501.0", 1)))
	req.Header.Set("X-Signature", signature)
	req.Header.Set("X-Payment-ID", pid.String())
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != 403 {
		t.Fatalf("tampered signature accepted: %d", res.Code)
	}
}

//go:build acquiremock

// The checkout demo isolates the invoice flow from the rest of the application.
package payment_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"uuid"

	"github.com/jackc/pgx/v5/pgtype"
	_ "github.com/jackc/pgx/v5/stdlib"

	httpadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/acquiremock"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/payment"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

type bookingFixture struct {
	ports.BookingRepository
	mu            sync.Mutex
	bookingRecord *model.Booking
	events        []ports.OutboxType
	tickets       []*model.Ticket
	messages      map[ports.InboxMessage]bool
	confirmed     chan struct{}
}

func (f *bookingFixture) GetByID(_ context.Context, id model.BookingID) (*model.Booking, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bookingRecord == nil || f.bookingRecord.ID != id {
		return nil, model.ErrNotFound
	}
	copy := *f.bookingRecord
	copy.Seats = append([]model.Seat(nil), f.bookingRecord.Seats...)
	return &copy, nil
}
func (f *bookingFixture) CountActiveByUser(context.Context, model.UserID) (int, error) { return 0, nil }
func (f *bookingFixture) CreateWithOutbox(_ context.Context, bookingRecord *model.Booking, o *ports.Outbox) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copy := *bookingRecord
	f.bookingRecord = &copy
	f.events = append(f.events, o.EventType)
	return nil
}
func (f *bookingFixture) UpdateWithOutbox(_ context.Context, bookingRecord *model.Booking, o *ports.Outbox) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, o.EventType)
	return nil
}
func (f *bookingFixture) SavePaymentResultWithOutbox(_ context.Context, m ports.InboxMessage, bookingRecord *model.Booking, tickets []*model.Ticket, o *ports.Outbox) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.messages[m] {
		return ports.ErrAlreadyProcessed
	}
	if f.bookingRecord.Status == model.BookingStatusPaid {
		return model.ErrBookingAlreadyPaid
	}
	if bookingRecord.Status != model.BookingStatusPaid || len(tickets) != 1 {
		return errors.New("test expected a valid payment and one ticket")
	}
	copy := *bookingRecord
	f.bookingRecord = &copy
	f.tickets = tickets
	f.events = append(f.events, o.EventType)
	f.messages[m] = true
	close(f.confirmed)
	return nil
}

type eventFixture struct {
	ports.EventRepository
	event *model.Event
}

func (f eventFixture) GetByID(context.Context, model.EventID) (*model.Event, error) {
	return f.event, nil
}

type userFixture struct{ u *model.User }

func (f userFixture) GetByID(context.Context, model.UserID) (*model.User, error) { return f.u, nil }
func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func TestExternalAcquireMock(t *testing.T) {
	gatewayURL := strings.TrimRight(os.Getenv("ACQUIREMOCK_URL"), "/")
	dsn := os.Getenv("PAYMENT_TEST_DATABASE_URL")
	secret := os.Getenv("PAYMENT_WEBHOOK_SECRET")
	if gatewayURL == "" || dsn == "" || secret == "" {
		t.Skip("set ACQUIREMOCK_URL, PAYMENT_TEST_DATABASE_URL and PAYMENT_WEBHOOK_SECRET")
	}
	manual := os.Getenv("PAYMENT_MANUAL") == "true"
	if !manual && os.Getenv("ACQUIREMOCK_DATABASE_URL") == "" {
		t.Fatal("automatic test needs ACQUIREMOCK_DATABASE_URL to read the test gateway's OTP")
	}
	timeout := time.Minute
	if manual {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	db, err := postgres.NewPoolFromDSN(ctx, dsn)
	require(t, err)
	defer db.Close()
	paths, err := filepath.Glob(filepath.Join("..", "..", "infra", "postgres", "migrations", "*.up.sql"))
	require(t, err)
	if len(paths) == 0 {
		t.Fatal("application migrations not found")
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		require(t, err)
		_, err = db.Exec(ctx, string(raw))
		require(t, err)
	}
	var buyerID pgtype.UUID
	require(t, db.QueryRow(ctx, `SELECT id FROM users WHERE name = 'ivan.cl'`).Scan(&buyerID))
	buyer := model.UserID(postgres.FromPGUUID(buyerID))
	var eventUUID pgtype.UUID
	require(t, db.QueryRow(ctx, `
		INSERT INTO events (owner_id, title, starts_at, ends_at)
		SELECT id, 'Payment demo', now() + interval '14 days', now() + interval '14 days 1 hour'
		FROM users WHERE name = 'olga.ow' RETURNING id`).Scan(&eventUUID))
	eventID := model.EventID(postgres.FromPGUUID(eventUUID))
	var seatUUID pgtype.UUID
	const price model.Money = 1500
	require(t, db.QueryRow(ctx, `
		INSERT INTO event_seats (event_id, row_label, seat_number, price)
		VALUES ($1, 'A', 1, $2) RETURNING id`, eventUUID, price).Scan(&seatUUID))
	seatID := postgres.FromPGUUID(seatUUID)
	stock := &bookingFixture{messages: map[ports.InboxMessage]bool{}, confirmed: make(chan struct{})}
	event := &model.Event{ID: eventID, Status: model.EventStatusPlanned, StartTime: time.Now().Add(14 * 24 * time.Hour), Seats: []*model.Seat{{ID: model.SeatID(seatID), EventID: eventID, Price: price, Status: model.SeatStatusFree}}}
	users := userFixture{u: &model.User{ID: buyer, Role: model.RoleClient}}
	bookingRecord, err := booking.NewCreateUseCase(stock, eventFixture{event: event}, users).Execute(ctx, booking.CreateInput{UserID: buyer, EventID: eventID, SeatIDs: []model.SeatID{model.SeatID(seatID)}})
	require(t, err)
	// The isolated booking fixture still needs an order for the invoice foreign key.
	_, err = db.Exec(ctx, `INSERT INTO orders(id,buyer_id,event_id,total,hold_expires_at) VALUES($1,$2,$3,$4,$5)`, postgres.ToPGUUID(uuid.UUID(bookingRecord.ID)), buyerID, eventUUID, bookingRecord.TotalPrice, bookingRecord.ExpiresAt)
	require(t, err)
	t.Logf("1. Original CreateUseCase: booking=%s amount=%d RUB", uuid.UUID(bookingRecord.ID), bookingRecord.TotalPrice)
	_, err = booking.NewPayUseCase(stock, users).Execute(ctx, booking.PayInput{UserID: buyer, BookingID: bookingRecord.ID})
	require(t, err)
	t.Log("2. Original PayUseCase: booking.pay.request recorded by the test adapter")
	callbackURL := env("ACQUIREMOCK_WEBHOOK_URL", "http://127.0.0.1:8091/webhook")
	provider, err := acquiremock.NewClient(acquiremock.Config{BaseURL: gatewayURL, PublicURL: env("ACQUIREMOCK_PUBLIC_URL", gatewayURL), WebhookURL: callbackURL, ReturnURL: "http://localhost/payment-result"})
	require(t, err)
	service, err := payment.NewService(stock, &postgres.InvoiceRepository{DB: db}, provider, "RUB")
	require(t, err)
	webhook, err := httpadapter.NewPaymentWebhook(secret, service, booking.NewConfirmPaymentUseCase(stock))
	require(t, err)
	var captureMu sync.Mutex
	var captured []byte
	var headers http.Header
	listener, err := net.Listen("tcp", env("PAYMENT_WEBHOOK_LISTEN", ":8091"))
	require(t, err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusBadRequest)
			return
		}
		captureMu.Lock()
		captured = append([]byte(nil), raw...)
		headers = r.Header.Clone()
		captureMu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(raw))
		webhook.ServeHTTP(w, r)
	}))
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()
	invoice, err := service.CreateInvoice(ctx, bookingRecord.ID, time.Now())
	require(t, err)
	t.Logf("3. REAL AcquireMock invoice=%s checkout=%s", invoice.PaymentID, invoice.PageURL)
	again, err := service.CreateInvoice(ctx, bookingRecord.ID, time.Now())
	require(t, err)
	if again.PaymentID != invoice.PaymentID {
		t.Fatal("repeat created another invoice")
	}
	if manual {
		t.Log("Open checkout above, use card 4444 4444 4444 4444, expiry 12/29, CVV 123. Read OTP from the gateway log; waiting up to 5 minutes.")
	} else {
		jar, _ := cookiejar.New(nil)
		browser := &http.Client{Jar: jar, Timeout: 15 * time.Second}
		resp, err := browser.Get(gatewayURL + "/checkout/" + invoice.PaymentID.String())
		require(t, err)
		// Upstream sets Secure cookies even on its localhost HTTP demo. Relax only
		// this automated test client's cookie so no provider source patch is needed.
		cookies := resp.Cookies()
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("checkout HTTP %d", resp.StatusCode)
		}
		u, err := url.Parse(gatewayURL)
		require(t, err)
		csrf := ""
		for _, cookie := range cookies {
			cookie.Secure = false
			if cookie.Name == "csrf_token" {
				csrf = cookie.Value
			}
		}
		jar.SetCookies(u, cookies)
		if csrf == "" {
			t.Fatal("missing checkout CSRF cookie")
		}
		resp, err = browser.PostForm(gatewayURL+"/api/pay/"+invoice.PaymentID.String(), url.Values{"card_number": {"4444444444444444"}, "expiry": {"12/29"}, "cvv": {"123"}, "email": {"payment-test@example.test"}, "csrf_token": {csrf}})
		require(t, err)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("card HTTP %d", resp.StatusCode)
		}
		providerDB, err := sql.Open("pgx", os.Getenv("ACQUIREMOCK_DATABASE_URL"))
		require(t, err)
		defer func() { _ = providerDB.Close() }()
		var otp string
		require(t, providerDB.QueryRowContext(ctx, `SELECT otp_code FROM payments WHERE id=$1`, invoice.PaymentID.String()).Scan(&otp))
		resp, err = browser.PostForm(gatewayURL+"/otp/verify/"+invoice.PaymentID.String(), url.Values{"otp_code": {otp}})
		require(t, err)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("OTP HTTP %d", resp.StatusCode)
		}
		var state string
		var count int
		require(t, providerDB.QueryRowContext(ctx, `SELECT status FROM payments WHERE id=$1`, invoice.PaymentID.String()).Scan(&state))
		require(t, providerDB.QueryRowContext(ctx, `SELECT count(*) FROM payments WHERE reference=$1`, uuid.UUID(bookingRecord.ID).String()).Scan(&count))
		if state != "paid" || count != 1 {
			t.Fatalf("provider status=%s invoices=%d", state, count)
		}
		t.Log("4. Real provider checkout and its generated OTP accepted")
	}
	select {
	case <-stock.confirmed:
	case <-ctx.Done():
		t.Fatal("signed provider webhook did not confirm the booking")
	}
	stock.mu.Lock()
	paid := stock.bookingRecord.Status
	ticketCount := len(stock.tickets)
	ticketID := stock.tickets[0].ID
	stock.mu.Unlock()
	if paid != model.BookingStatusPaid || ticketCount != 1 {
		t.Fatal("original confirmation did not issue one ticket")
	}
	t.Logf("5. REAL signed webhook -> original ConfirmPaymentUseCase: status=%s ticket=%s (test booking adapter)", paid, uuid.UUID(ticketID))
	captureMu.Lock()
	raw := append([]byte(nil), captured...)
	signedHeaders := headers.Clone()
	captureMu.Unlock()
	repeated := httptest.NewRequest("POST", "/webhook", bytes.NewReader(raw))
	repeated.Header = signedHeaders
	result := httptest.NewRecorder()
	webhook.ServeHTTP(result, repeated)
	stock.mu.Lock()
	ticketCount = len(stock.tickets)
	stock.mu.Unlock()
	if result.Code != 200 || ticketCount != 1 {
		t.Fatal("duplicate webhook issued another ticket")
	}
	t.Log("6. Replayed provider webhook: HTTP 200, still one ticket. Payment-module integration PASS.")
}

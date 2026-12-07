//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	httpadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/acquiremock"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	eventcase "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/integration"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func TestPostgresTransactionsAndGateway(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	db, e := sql.Open("pgx", dsn)
	must(t, e)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(60)
	s := postgres.New(db)
	must(t, s.Migrate(ctx, filepath.Join("..", "..", "..", "..", "..", "migrations", "db")))
	must(t, s.Migrate(ctx, filepath.Join("..", "..", "..", "..", "..", "migrations", "db")))
	br := &postgres.Bookings{Store: s}
	er := &postgres.Events{Store: s}
	ur := &postgres.Users{Store: s}
	buyer := model.UserID(uuid.MustParse("20000000-0000-4000-8000-000000000001"))
	event := model.EventID(uuid.MustParse("40000000-0000-4000-8000-000000000001"))
	ev, e := er.GetByID(ctx, event)
	must(t, e)
	create := booking.NewCreateUseCase(br, er, ur)
	makeBooking := func(seat int) *model.Booking {
		b, e := create.Execute(ctx, booking.CreateInput{UserID: buyer, EventID: event, SeatIDs: []model.SeatID{ev.Seats[seat].ID}})
		must(t, e)
		return b
	}
	t.Run("50 concurrent requests produce one hold", func(t *testing.T) {
		var wins atomic.Int32
		var wg sync.WaitGroup
		var winner *model.Booking
		var mu sync.Mutex
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b, e := create.Execute(ctx, booking.CreateInput{UserID: buyer, EventID: event, SeatIDs: []model.SeatID{ev.Seats[0].ID}})
				if e == nil {
					wins.Add(1)
					mu.Lock()
					winner = b
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("winners=%d", wins.Load())
		}
		_, e := booking.NewCancelUseCase(br, ur).Execute(ctx, booking.CancelInput{UserID: buyer, BookingID: winner.ID})
		must(t, e)
	})
	t.Run("outbox failure rolls back reservation", func(t *testing.T) {
		seat := *ev.Seats[1]
		b, e := model.NewBooking(buyer, event, []model.Seat{seat}, time.Now())
		must(t, e)
		e = br.CreateWithOutbox(ctx, b, ports.NewOutbox(ports.OutboxBookingCreated, []byte("invalid json")))
		if e == nil {
			t.Fatal("expected failing outbox")
		}
		_, e = br.GetByID(ctx, b.ID)
		if !errors.Is(e, model.ErrNotFound) {
			t.Fatalf("order escaped rollback: %v", e)
		}
		fresh, e := er.GetByID(ctx, event)
		must(t, e)
		for _, v := range fresh.Seats {
			if v.ID == seat.ID && v.Status != model.SeatStatusFree {
				t.Fatal("hold escaped rollback")
			}
		}
	})
	gatewayURL := os.Getenv("TEST_GATEWAY_URL")
	if gatewayURL == "" {
		t.Skip("TEST_GATEWAY_URL required for acquiring scenarios")
	}
	gateway := acquiremock.New(gatewayURL, gatewayURL, "http://localhost:8080", "http://127.0.0.1:59999/webhook", "integration-token")
	payments := &integration.Payments{Repo: s, Bookings: br, Gateway: gateway, Inbox: s}
	webhooks := httptest.NewUnstartedServer(httpadapter.NewServer(&httpadapter.Dependencies{Payments: payments}, httpadapter.Config{WebhookSecret: "integration-secret"}).Routes())
	listener, e := net.Listen("tcp", "127.0.0.1:59999")
	must(t, e)
	_ = webhooks.Listener.Close()
	webhooks.Listener = listener
	webhooks.Start()
	defer webhooks.Close()
	pay := booking.NewPayUseCase(br, ur)
	confirm := booking.NewConfirmPaymentUseCase(br, s)
	refundConfirm := booking.NewConfirmRefundUseCase(br, s)
	charge := func(b *model.Booking) *ports.Payment {
		_, e := pay.Execute(ctx, booking.PayInput{UserID: buyer, BookingID: b.ID})
		must(t, e)
		must(t, payments.ProcessPay(ctx, uuid.UUID(b.ID), uuid.New()))
		p, e := s.GetPayment(ctx, b.ID)
		must(t, e)
		must(t, payments.ProcessPay(ctx, uuid.UUID(b.ID), uuid.New()))
		p2, e := s.GetPayment(ctx, b.ID)
		must(t, e)
		if p.ExternalID != p2.ExternalID {
			t.Fatal("second invoice created")
		}
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
		resp, e := client.Get(p.PageURL)
		must(t, e)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("checkout %d", resp.StatusCode)
		}
		u, _ := url.Parse(gatewayURL)
		csrf := ""
		for _, cookie := range jar.Cookies(u) {
			if cookie.Name == "csrf_token" {
				csrf = cookie.Value
			}
		}
		if csrf == "" {
			t.Fatal("no checkout CSRF cookie")
		}
		resp, e = client.PostForm(gatewayURL+"/api/pay/"+p.ExternalID.String(), url.Values{"card_number": {"4444444444444444"}, "expiry": {"12/29"}, "cvv": {"123"}, "email": {"integration@example.test"}, "csrf_token": {csrf}})
		must(t, e)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("card payment %d", resp.StatusCode)
		}
		resp, e = client.PostForm(gatewayURL+"/otp/verify/"+p.ExternalID.String(), url.Values{"otp_code": {"1234"}})
		must(t, e)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("OTP %d", resp.StatusCode)
		}
		// Provider sends its real signed webhook to the application's HTTP adapter.
		deadline := time.Now().Add(5 * time.Second)
		for {
			current, err := s.GetPayment(ctx, b.ID)
			must(t, err)
			if current.Status == "paid" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("provider webhook did not confirm payment")
			}
			time.Sleep(20 * time.Millisecond)
		}
		// Reconciliation is also idempotent after a successful webhook.
		must(t, payments.Reconcile(ctx, *p))
		return p
	}
	compensate := func(b *model.Booking, p *ports.Payment) {
		must(t, payments.ProcessRefund(ctx, uuid.UUID(b.ID), uuid.New()))
		_, e := refundConfirm.Execute(ctx, booking.ConfirmRefundInput{BookingID: b.ID, MessageID: uuid.New(), Amount: p.Amount, RefundID: "integration-refund"})
		must(t, e)
		final, e := br.GetByID(ctx, b.ID)
		must(t, e)
		if final.Status != model.BookingStatusRefunded {
			t.Fatalf("status=%s", final.Status)
		}
	}
	t.Run("paid tickets duplicate confirmation full refund and resale", func(t *testing.T) {
		b := makeBooking(2)
		p := charge(b)
		message := uuid.New()
		final, tickets, e := confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: message})
		must(t, e)
		if final.Status != model.BookingStatusPaid || len(tickets) != 1 {
			t.Fatal("tickets not issued")
		}
		_, _, e = confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: message})
		if !errors.Is(e, ports.ErrAlreadyProcessed) {
			t.Fatalf("duplicate=%v", e)
		}
		wrong := ports.PaymentNotice{PaymentID: p.ExternalID, BookingID: p.BookingID, Amount: p.Amount + 1, Currency: "RUB", Status: "paid"}
		if e = s.AcceptNotice(ctx, wrong); !errors.Is(e, ports.ErrPaymentMismatch) {
			t.Fatalf("wrong amount accepted: %v", e)
		}
		wrong.Amount = p.Amount
		wrong.Currency = "USD"
		if e = s.AcceptNotice(ctx, wrong); !errors.Is(e, ports.ErrPaymentMismatch) {
			t.Fatalf("wrong currency accepted: %v", e)
		}
		_, e = booking.NewRefundUseCase(br, ur, er).Execute(ctx, booking.RefundInput{UserID: buyer, BookingID: b.ID})
		must(t, e)
		compensate(b, p)
		resale := makeBooking(2)
		_, e = booking.NewCancelUseCase(br, ur).Execute(ctx, booking.CancelInput{UserID: buyer, BookingID: resale.ID})
		must(t, e)
	})
	t.Run("expired paid order automatically compensates without freeing another hold", func(t *testing.T) {
		b := makeBooking(3)
		p := charge(b)
		_, e = db.Exec(`UPDATE orders SET hold_expires_at=now()-interval '1 second' WHERE id=$1`, uuid.UUID(b.ID))
		must(t, e)
		_, e = db.Exec(`UPDATE event_seats SET expires_at=now()-interval '1 second' WHERE reserved_order_id=$1`, uuid.UUID(b.ID))
		must(t, e)
		must(t, br.Release(ctx, b.ID))
		replacement := makeBooking(3)
		final, tickets, e := confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: uuid.New()})
		must(t, e)
		if final.Status != model.BookingStatusFailed || len(tickets) != 0 {
			t.Fatal("expired order got tickets")
		}
		compensate(b, p)
		var owner uuid.UUID
		must(t, db.QueryRow(`SELECT reserved_order_id FROM event_seats WHERE id=$1`, uuid.UUID(ev.Seats[3].ID)).Scan(&owner))
		if owner != uuid.UUID(replacement.ID) {
			t.Fatal("compensation freed replacement reservation")
		}
		_, e = booking.NewCancelUseCase(br, ur).Execute(ctx, booking.CancelInput{UserID: buyer, BookingID: replacement.ID})
		must(t, e)
	})
	t.Run("cancelled order paid late compensates", func(t *testing.T) {
		b := makeBooking(4)
		p := charge(b)
		_, e := booking.NewCancelUseCase(br, ur).Execute(ctx, booking.CancelInput{UserID: buyer, BookingID: b.ID})
		must(t, e)
		_, ts, e := confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: uuid.New()})
		must(t, e)
		if len(ts) != 0 {
			t.Fatal("cancelled order got tickets")
		}
		compensate(b, p)
	})
	t.Run("unavailable seat compensates instead of retrying issuance forever", func(t *testing.T) {
		b := makeBooking(5)
		p := charge(b)
		_, e := db.Exec(`UPDATE event_seats SET status='free',expires_at=NULL,reserved_order_id=NULL WHERE reserved_order_id=$1`, uuid.UUID(b.ID))
		must(t, e)
		final, ts, e := confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: uuid.New()})
		must(t, e)
		if final.Status != model.BookingStatusFailed || len(ts) != 0 {
			t.Fatal("unavailable seat got tickets")
		}
		compensate(b, p)
	})
	t.Run("organizer cancellation requests refunds", func(t *testing.T) {
		b := makeBooking(6)
		p := charge(b)
		_, _, e := confirm.Execute(ctx, booking.ConfirmPaymentInput{BookingID: b.ID, MessageID: uuid.New()})
		must(t, e)
		owner := model.UserID(uuid.MustParse("10000000-0000-4000-8000-000000000001"))
		must(t, eventcase.NewCancelUseCase(er, br, ur).Execute(ctx, eventcase.CancelInput{OwnerID: owner, EventID: event}))
		must(t, payments.CancelEventPayments(ctx, uuid.UUID(event), uuid.New()))
		compensate(b, p)
	})

}

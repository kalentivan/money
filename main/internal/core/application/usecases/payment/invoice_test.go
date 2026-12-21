package payment

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

var testNow = time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

type bookingReaderStub struct {
	booking *model.Booking
	err     error
}

func (r bookingReaderStub) GetByID(context.Context, model.BookingID) (*model.Booking, error) {
	return r.booking, r.err
}

type invoiceStore struct {
	mu         sync.Mutex
	invoice    ports.Invoice
	exists     bool
	saveErr    error
	releaseErr error
}

func (r *invoiceStore) GetByBooking(_ context.Context, id model.BookingID) (ports.Invoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.exists || r.invoice.BookingID != id {
		return ports.Invoice{}, model.ErrNotFound
	}
	return r.invoice, nil
}
func (r *invoiceStore) GetByPayment(_ context.Context, id uuid.UUID) (ports.Invoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.exists || r.invoice.PaymentID != id {
		return ports.Invoice{}, model.ErrNotFound
	}
	return r.invoice, nil
}
func (r *invoiceStore) Reserve(_ context.Context, invoice ports.Invoice) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exists {
		return false, nil
	}
	r.invoice = invoice
	r.exists = true
	return true, nil
}
func (r *invoiceStore) Release(ctx context.Context, invoice ports.Invoice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.releaseErr != nil {
		return r.releaseErr
	}
	if r.exists && r.invoice == invoice {
		r.exists = false
	}
	return nil
}

func (r *invoiceStore) Save(_ context.Context, invoice ports.Invoice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return r.saveErr
	}
	r.invoice = invoice
	return nil
}

type gatewayStub struct {
	calls atomic.Int32
	err   error
}

func (g *gatewayStub) CreateInvoice(_ context.Context, invoice ports.Invoice) (ports.Invoice, error) {
	g.calls.Add(1)
	if g.err != nil {
		return invoice, g.err
	}
	invoice.PaymentID = uuid.New()
	invoice.PageURL = "https://provider/checkout/" + invoice.PaymentID.String()
	return invoice, nil
}

func newFixture(t *testing.T) (*Service, *model.Booking, *invoiceStore, *gatewayStub) {
	t.Helper()
	booking := &model.Booking{ID: model.NewBookingID(), Status: model.BookingStatusPending, TotalPrice: 1500, ExpiresAt: testNow.Add(time.Hour)}
	store, gateway := &invoiceStore{}, &gatewayStub{}
	service, err := NewService(bookingReaderStub{booking: booking}, store, gateway, "RUB")
	if err != nil {
		t.Fatal(err)
	}
	return service, booking, store, gateway
}

func TestCreateInvoice(t *testing.T) {
	tests := []struct {
		name    string
		status  model.BookingStatus
		expired bool
		wantErr error
	}{
		{name: "pending", status: model.BookingStatusPending},
		{name: "cancelled", status: model.BookingStatusCancelled, wantErr: model.ErrBookingPay},
		{name: "expiry boundary", status: model.BookingStatusPending, expired: true, wantErr: model.ErrBookingExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, booking, _, gateway := newFixture(t)
			booking.Status = tt.status
			now := testNow
			if tt.expired {
				now = booking.ExpiresAt
			}
			invoice, err := service.CreateInvoice(context.Background(), booking.ID, now)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error=%v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if gateway.calls.Load() != 0 {
					t.Fatal("gateway called for unpayable booking")
				}
				return
			}
			if invoice.Amount != booking.TotalPrice {
				t.Fatal("invoice did not use authoritative booking price")
			}
			repeated, err := service.CreateInvoice(context.Background(), booking.ID, now)
			if err != nil || repeated.PaymentID != invoice.PaymentID || gateway.calls.Load() != 1 {
				t.Fatalf("duplicate invoice: %+v, error=%v", repeated, err)
			}
		})
	}
}

func TestCreateInvoiceRevalidatesExistingAttempt(t *testing.T) {
	for _, tt := range []struct {
		name    string
		change  func(*model.Booking)
		wantErr error
	}{
		{"cancelled", func(b *model.Booking) { b.Status = model.BookingStatusCancelled }, model.ErrBookingPay},
		{"expired", func(b *model.Booking) { b.ExpiresAt = testNow }, model.ErrBookingExpired},
		{"price changed", func(b *model.Booking) { b.TotalPrice++ }, ports.ErrPaymentMismatch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, booking, _, gateway := newFixture(t)
			if _, err := service.CreateInvoice(context.Background(), booking.ID, testNow); err != nil {
				t.Fatal(err)
			}
			tt.change(booking)
			_, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
			if !errors.Is(err, tt.wantErr) || gateway.calls.Load() != 1 {
				t.Fatalf("stale invoice accepted: %v", err)
			}
		})
	}
}

func TestConcurrentRequests(t *testing.T) {
	service, booking, _, gateway := newFixture(t)
	var requests sync.WaitGroup
	for range 30 {
		requests.Add(1)
		go func() {
			defer requests.Done()
			_, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
			if err != nil && !errors.Is(err, ports.ErrInvoiceCreating) {
				t.Errorf("create invoice: %v", err)
			}
		}()
	}
	requests.Wait()
	if got := gateway.calls.Load(); got != 1 {
		t.Fatalf("provider calls=%d, want 1", got)
	}
}

func TestCreateInvoiceRetriesAfterGatewayUnavailable(t *testing.T) {
	service, booking, store, gateway := newFixture(t)
	gateway.err = errors.Join(ports.ErrInvoiceNotSent, context.Canceled)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.CreateInvoice(ctx, booking.ID, testNow); !errors.Is(err, ports.ErrInvoiceNotSent) || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected retryable transport error, got %v", err)
	}
	if _, err := store.GetByBooking(context.Background(), booking.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("pending reservation was not released: %v", err)
	}
	gateway.err = nil
	invoice, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
	if err != nil || invoice.PaymentID == uuid.Nil() || gateway.calls.Load() != 2 {
		t.Fatalf("invoice=%+v calls=%d error=%v", invoice, gateway.calls.Load(), err)
	}
}

func TestCreateInvoiceKeepsReservationWhenReleaseFails(t *testing.T) {
	service, booking, store, gateway := newFixture(t)
	gateway.err = ports.ErrInvoiceNotSent
	store.releaseErr = errors.New("database unavailable")
	_, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
	if !errors.Is(err, ports.ErrInvoiceCreating) || !errors.Is(err, store.releaseErr) {
		t.Fatalf("release failure lost: %v", err)
	}
	if _, err = service.CreateInvoice(context.Background(), booking.ID, testNow); !errors.Is(err, ports.ErrInvoiceCreating) || gateway.calls.Load() != 1 {
		t.Fatalf("unconfirmed release allowed a second request: %v", err)
	}
}

func TestUnknownProviderOutcome(t *testing.T) {
	service, booking, _, gateway := newFixture(t)
	cause := context.DeadlineExceeded
	gateway.err = cause
	_, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
	if !errors.Is(err, ports.ErrInvoiceCreating) || !errors.Is(err, cause) {
		t.Fatalf("lost uncertainty or original error: %v", err)
	}
	_, err = service.CreateInvoice(context.Background(), booking.ID, testNow)
	if !errors.Is(err, ports.ErrInvoiceCreating) || gateway.calls.Load() != 1 {
		t.Fatal("uncertain operation was retried")
	}
}

func TestSaveFailurePreservesProviderInvoice(t *testing.T) {
	service, booking, store, gateway := newFixture(t)
	cause := errors.New("database connection lost")
	store.saveErr = cause
	invoice, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
	if !errors.Is(err, ports.ErrInvoiceCreating) || !errors.Is(err, cause) {
		t.Fatalf("save error=%v", err)
	}
	if invoice.PaymentID == uuid.Nil() || invoice.PageURL == "" {
		t.Fatal("provider invoice lost; reconciliation is impossible")
	}
	_, err = service.CreateInvoice(context.Background(), booking.ID, testNow)
	if !errors.Is(err, ports.ErrInvoiceCreating) || gateway.calls.Load() != 1 {
		t.Fatal("save failure caused another provider request")
	}
}

func TestVerify(t *testing.T) {
	tests := []struct {
		name         string
		delta        model.Money
		currency     string
		otherBooking bool
		wantErr      error
	}{
		{name: "fixed provider currency"},
		{name: "explicit RUB", currency: "RUB"},
		{name: "wrong amount", delta: 1, currency: "RUB", wantErr: ports.ErrPaymentMismatch},
		{name: "wrong currency", currency: "USD", wantErr: ports.ErrPaymentMismatch},
		{name: "wrong reference", otherBooking: true, currency: "RUB", wantErr: ports.ErrPaymentMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, booking, _, _ := newFixture(t)
			invoice, err := service.CreateInvoice(context.Background(), booking.ID, testNow)
			if err != nil {
				t.Fatal(err)
			}
			bookingID := booking.ID
			if tt.otherBooking {
				bookingID = model.NewBookingID()
			}
			_, err = service.Verify(context.Background(), invoice.PaymentID, bookingID, invoice.Amount+tt.delta, tt.currency)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("verify error=%v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestServiceRequiresDependencies(t *testing.T) {
	if _, err := NewService(nil, &invoiceStore{}, &gatewayStub{}, "RUB"); err == nil {
		t.Fatal("missing booking reader accepted")
	}
	if _, err := NewService(bookingReaderStub{}, &invoiceStore{}, &gatewayStub{}, ""); err == nil {
		t.Fatal("empty currency accepted")
	}
}

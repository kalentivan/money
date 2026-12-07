package payment

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type bookings struct {
	ports.BookingRepository
	b *model.Booking
}

func (r bookings) GetByID(context.Context, model.BookingID) (*model.Booking, error) { return r.b, nil }

type invoices struct {
	mu     sync.Mutex
	i      ports.Invoice
	exists bool
}

func (r *invoices) GetByBooking(context.Context, model.BookingID) (ports.Invoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.exists {
		return r.i, model.ErrNotFound
	}
	return r.i, nil
}
func (r *invoices) GetByPayment(ctx context.Context, id uuid.UUID) (ports.Invoice, error) {
	i, e := r.GetByBooking(ctx, model.BookingID{})
	if e == nil && i.PaymentID != id {
		e = model.ErrNotFound
	}
	return i, e
}
func (r *invoices) Reserve(_ context.Context, i ports.Invoice) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exists {
		return false, nil
	}
	r.i = i
	r.exists = true
	return true, nil
}
func (r *invoices) Save(_ context.Context, i ports.Invoice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.i = i
	return nil
}

type gateway struct {
	calls atomic.Int32
	fail  bool
}

func (g *gateway) CreateInvoice(_ context.Context, i ports.Invoice) (ports.Invoice, error) {
	g.calls.Add(1)
	if g.fail {
		return i, errors.New("HTTP response lost")
	}
	i.PaymentID = uuid.New()
	i.PageURL = "http://provider/checkout/" + i.PaymentID.String()
	return i, nil
}
func fixture() (*Service, *model.Booking, *gateway) {
	b := &model.Booking{ID: model.NewBookingID(), Status: model.BookingStatusPending, TotalPrice: 1500, ExpiresAt: time.Now().Add(time.Hour)}
	g := &gateway{}
	return &Service{Bookings: bookings{b: b}, Invoices: &invoices{}, Gateway: g, Currency: "RUB"}, b, g
}
func TestCreateInvoice(t *testing.T) {
	for _, tt := range []struct {
		name    string
		status  model.BookingStatus
		expired bool
		want    error
	}{{"pending", model.BookingStatusPending, false, nil}, {"cancelled", model.BookingStatusCancelled, false, model.ErrBookingPay}, {"expired boundary", model.BookingStatusPending, true, model.ErrBookingExpired}} {
		t.Run(tt.name, func(t *testing.T) {
			s, b, g := fixture()
			b.Status = tt.status
			now := time.Now()
			if tt.expired {
				now = b.ExpiresAt
			}
			i, e := s.CreateInvoice(context.Background(), b.ID, now)
			if !errors.Is(e, tt.want) {
				t.Fatalf("error=%v, want %v", e, tt.want)
			}
			if tt.want == nil {
				if i.Amount != b.TotalPrice {
					t.Fatal("wrong server price")
				}
				again, e := s.CreateInvoice(context.Background(), b.ID, now)
				if e != nil || again.PaymentID != i.PaymentID || g.calls.Load() != 1 {
					t.Fatal("duplicate created another invoice")
				}
			} else if g.calls.Load() != 0 {
				t.Fatal("gateway called for unpayable booking")
			}
		})
	}
}
func TestConcurrentRequests(t *testing.T) {
	s, b, g := fixture()
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := s.CreateInvoice(context.Background(), b.ID, time.Now())
			if e != nil && !errors.Is(e, ports.ErrInvoiceCreating) {
				t.Errorf("create: %v", e)
			}
		}()
	}
	wg.Wait()
	if g.calls.Load() != 1 {
		t.Fatalf("gateway calls=%d", g.calls.Load())
	}
}
func TestUnknownProviderOutcome(t *testing.T) {
	s, b, g := fixture()
	g.fail = true
	_, e := s.CreateInvoice(context.Background(), b.ID, time.Now())
	if e == nil {
		t.Fatal("lost response accepted")
	}
	_, e = s.CreateInvoice(context.Background(), b.ID, time.Now())
	if !errors.Is(e, ports.ErrInvoiceCreating) || g.calls.Load() != 1 {
		t.Fatal("uncertain operation retried")
	}
}
func TestVerify(t *testing.T) {
	for _, tt := range []struct {
		name     string
		delta    model.Money
		currency string
		other    bool
		want     bool
	}{{"fixed currency", 0, "", false, true}, {"explicit RUB", 0, "RUB", false, true}, {"wrong amount", 1, "RUB", false, false}, {"wrong currency", 0, "USD", false, false}, {"wrong reference", 0, "RUB", true, false}} {
		t.Run(tt.name, func(t *testing.T) {
			s, b, _ := fixture()
			i, e := s.CreateInvoice(context.Background(), b.ID, time.Now())
			if e != nil {
				t.Fatal(e)
			}
			id := b.ID
			if tt.other {
				id = model.NewBookingID()
			}
			_, e = s.Verify(context.Background(), i.PaymentID, id, i.Amount+tt.delta, tt.currency)
			if (e == nil) != tt.want {
				t.Fatalf("verification=%v", e)
			}
		})
	}
}

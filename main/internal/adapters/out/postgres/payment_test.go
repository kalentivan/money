//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestInvoiceRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL must point to a dedicated empty test DB")
	}
	ctx := context.Background()
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	for _, path := range []string{filepath.Join("..", "..", "..", "..", "..", "migrations", "db", "0001_schema.sql"), filepath.Join("..", "..", "..", "..", "..", "migrations", "db", "0002_seed.sql"), filepath.Join("..", "..", "..", "..", "..", "payments", "migrations", "001_invoices.sql")} {
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.ExecContext(ctx, string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	id := uuid.New()
	_, e = db.ExecContext(ctx, `INSERT INTO orders(id,buyer_id,event_id,total,hold_expires_at) VALUES($1,'20000000-0000-4000-8000-000000000001','40000000-0000-4000-8000-000000000001',1500,now()+interval '10 minutes')`, id)
	if e != nil {
		t.Fatal(e)
	}
	repo := &InvoiceRepository{DB: db}
	i := ports.Invoice{BookingID: model.BookingID(id), Amount: 1500, Currency: "RUB"}
	var winners atomic.Int32
	var wg sync.WaitGroup
	for n := 0; n < 30; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			won, e := repo.Reserve(ctx, i)
			if e != nil {
				t.Error(e)
			}
			if won {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("reserved=%d", winners.Load())
	}
	pending, e := repo.GetByBooking(ctx, i.BookingID)
	if e != nil || pending.PaymentID != uuid.Nil {
		t.Fatalf("pending=%+v %v", pending, e)
	}
	i.PaymentID = uuid.New()
	i.PageURL = "https://provider/checkout/" + i.PaymentID.String()
	if e = repo.Save(ctx, i); e != nil {
		t.Fatal(e)
	}
	got, e := repo.GetByPayment(ctx, i.PaymentID)
	if e != nil || got != i {
		t.Fatalf("saved=%+v %v", got, e)
	}
	i.PaymentID = uuid.New()
	if e = repo.Save(ctx, i); !errors.Is(e, ports.ErrPaymentMismatch) {
		t.Fatalf("external ID overwritten: %v", e)
	}
}

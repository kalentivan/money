//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func TestInvoiceRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL must point to a dedicated empty test DB")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := filepath.Join("..", "..", "..", "..", "..")
	for _, path := range []string{
		filepath.Join(root, "migrations", "db", "0001_schema.sql"),
		filepath.Join(root, "migrations", "db", "0002_seed.sql"),
		filepath.Join(root, "payments", "migrations", "001_invoices.sql"),
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	bookingID := uuid.New()
	_, err = db.ExecContext(ctx, `
      INSERT INTO orders (id, buyer_id, event_id, total, hold_expires_at)
      VALUES ($1, '20000000-0000-4000-8000-000000000001',
        '40000000-0000-4000-8000-000000000001', 1500, now() + interval '10 minutes')`, bookingID)
	if err != nil {
		t.Fatal(err)
	}
	repo := &InvoiceRepository{DB: db}
	invoice := ports.Invoice{BookingID: model.BookingID(bookingID), Amount: 1500, Currency: "RUB"}
	if _, err := repo.GetByBooking(ctx, invoice.BookingID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("missing booking invoice: %v", err)
	}
	if _, err := repo.GetByPayment(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("missing provider invoice: %v", err)
	}

	var winners atomic.Int32
	var workers sync.WaitGroup
	for range 30 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			reserved, err := repo.Reserve(ctx, invoice)
			if err != nil {
				t.Error(err)
			}
			if reserved {
				winners.Add(1)
			}
		}()
	}
	workers.Wait()
	if winners.Load() != 1 {
		t.Fatalf("reserved=%d, want one", winners.Load())
	}
	pending, err := repo.GetByBooking(ctx, invoice.BookingID)
	if err != nil || pending != invoice {
		t.Fatalf("pending=%+v error=%v", pending, err)
	}
	invoice.PaymentID = uuid.New()
	invoice.PageURL = "https://provider/checkout/" + invoice.PaymentID.String()
	if err := repo.Save(ctx, invoice); err != nil {
		t.Fatal(err)
	}
	// Repeating the same save is safe after an uncertain connection outcome.
	if err := repo.Save(ctx, invoice); err != nil {
		t.Fatalf("repeat save: %v", err)
	}
	for _, changed := range []ports.Invoice{
		{BookingID: invoice.BookingID, PaymentID: uuid.New(), Amount: invoice.Amount, Currency: invoice.Currency, PageURL: invoice.PageURL},
		{BookingID: invoice.BookingID, PaymentID: invoice.PaymentID, Amount: invoice.Amount + 1, Currency: invoice.Currency, PageURL: invoice.PageURL},
		{BookingID: invoice.BookingID, PaymentID: invoice.PaymentID, Amount: invoice.Amount, Currency: "USD", PageURL: invoice.PageURL},
	} {
		if err := repo.Save(ctx, changed); !errors.Is(err, ports.ErrPaymentMismatch) {
			t.Fatalf("invoice overwritten with %+v: %v", changed, err)
		}
	}
	got, err := repo.GetByPayment(ctx, invoice.PaymentID)
	if err != nil || got != invoice {
		t.Fatalf("saved=%+v error=%v", got, err)
	}
}

//go:build integration

package payment_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
)

func TestInvoiceRepository(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL must point to a dedicated empty test DB")
	}
	ctx := context.Background()
	db, err := postgres.NewPoolFromDSN(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	migrations := filepath.Join("..", "..", "infra", "postgres", "migrations")
	paths, err := filepath.Glob(filepath.Join(migrations, "*.up.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("find application migrations: %v", err)
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	bookingID := uuid.New()
	_, err = db.Exec(ctx, `
      WITH event AS (
        INSERT INTO events (owner_id, title, starts_at, ends_at)
        SELECT id, 'Invoice repository test', now() + interval '1 day', now() + interval '25 hours'
        FROM users WHERE name = 'olga.ow' RETURNING id
      )
      INSERT INTO orders (id, buyer_id, event_id, total, hold_expires_at)
      SELECT $1, users.id, event.id, 1500, now() + interval '10 minutes'
      FROM users CROSS JOIN event WHERE users.name = 'ivan.cl'`, postgres.ToPGUUID(bookingID))
	if err != nil {
		t.Fatal(err)
	}
	repo := &postgres.InvoiceRepository{DB: db}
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
	if err := repo.Release(ctx, invoice); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByBooking(ctx, invoice.BookingID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("pending reservation after release: %v", err)
	}
	if reserved, err := repo.Reserve(ctx, invoice); err != nil || !reserved {
		t.Fatalf("could not reserve again: reserved=%v error=%v", reserved, err)
	}
	attempt := invoice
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
	if err := repo.Release(ctx, attempt); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByPayment(ctx, invoice.PaymentID)
	if err != nil || got != invoice {
		t.Fatalf("saved=%+v error=%v", got, err)
	}
	rollback, err := os.ReadFile(filepath.Join(migrations, "0004_payment_invoices.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(rollback)); err != nil {
		t.Fatal(err)
	}
	var orderExists bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE id = $1)`, postgres.ToPGUUID(bookingID)).Scan(&orderExists); err != nil || !orderExists {
		t.Fatalf("invoice rollback must preserve orders: exists=%v error=%v", orderExists, err)
	}
}

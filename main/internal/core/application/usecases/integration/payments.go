// Package integration coordinates external payment operations through ports.
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"time"
)

type Payments struct {
	Repo     ports.PaymentRepository
	Bookings ports.BookingRepository
	Gateway  ports.Gateway
	Inbox    ports.InboxRepository
}

func (u *Payments) ProcessPay(ctx context.Context, id uuid.UUID, message uuid.UUID) error {
	msg := ports.NewInboxMessage("gateway.pay.request", message)
	done, e := u.Inbox.IsProcessed(ctx, msg)
	if e != nil {
		return e
	}
	if done {
		return nil
	}
	p, e := u.Repo.PreparePayment(ctx, model.BookingID(id))
	if e != nil {
		return e
	}
	if p.ExternalID == uuid.Nil {
		invoice, e := u.Gateway.Create(ctx, *p)
		if e != nil {
			return e
		}
		if e = u.Repo.SaveInvoice(ctx, *p, invoice); e != nil {
			return e
		}
	}
	return u.Repo.CompleteRequest(ctx, msg, nil)
}
func (u *Payments) ProcessRefund(ctx context.Context, id uuid.UUID, message uuid.UUID) error {
	msg := ports.NewInboxMessage("gateway.refund.request", message)
	done, e := u.Inbox.IsProcessed(ctx, msg)
	if e != nil {
		return e
	}
	if done {
		return nil
	}
	p, e := u.Repo.GetPayment(ctx, model.BookingID(id))
	if e != nil {
		return e
	}
	if p.ExternalID == uuid.Nil {
		return ports.ErrConflict
	}
	refund, e := u.Gateway.Refund(ctx, *p)
	if e != nil {
		return e
	}
	if e = u.Repo.AcceptNotice(ctx, ports.PaymentNotice{PaymentID: p.ExternalID, BookingID: id, Amount: p.Amount, Currency: p.Currency, Status: "refunded", RefundID: refund}); e != nil {
		return e
	}
	return u.Repo.CompleteRequest(ctx, msg, nil)
}
func (u *Payments) Notice(ctx context.Context, n ports.PaymentNotice) error {
	if n.BookingID == uuid.Nil || n.PaymentID == uuid.Nil || n.Amount <= 0 || n.Currency != "RUB" || (n.Status != "paid" && n.Status != "refunded") {
		return ports.ErrPaymentMismatch
	}
	return u.Repo.AcceptNotice(ctx, n)
}

// Reconcile recovers a provider charge committed before its webhook was sent.
func (u *Payments) Reconcile(ctx context.Context, p ports.Payment) error {
	if p.ExternalID == uuid.Nil {
		return nil
	}
	i, e := u.Gateway.Get(ctx, p.ExternalID)
	if e != nil {
		return e
	}
	if i.Reference != p.BookingID.String() || i.ID != p.ExternalID || i.Amount != p.Amount || i.Currency != p.Currency {
		return ports.ErrPaymentMismatch
	}
	if i.Status == "failed" || i.Status == "expired" {
		return u.Repo.RecordFailure(ctx, p.ID)
	}
	if i.Status != "paid" && i.Status != "refunded" {
		return nil
	}
	return u.Notice(ctx, ports.PaymentNotice{PaymentID: p.ExternalID, BookingID: p.BookingID, Amount: p.Amount, Currency: p.Currency, Status: i.Status, RefundID: i.RefundID})
}
func DecodeBooking(raw []byte) (uuid.UUID, error) {
	var p struct {
		ID string `json:"booking_id"`
	}
	if e := json.Unmarshal(raw, &p); e != nil {
		return uuid.Nil, e
	}
	id, e := uuid.Parse(p.ID)
	if e != nil || id == uuid.Nil {
		return uuid.Nil, errors.New("invalid booking_id")
	}
	return id, nil
}

// CancelEventPayments schedules compensation for every paid booking of a cancelled event.
func (u *Payments) CancelEventPayments(ctx context.Context, eventID, message uuid.UUID) error {
	msg := ports.NewInboxMessage("payments.event.cancelled", message)
	done, e := u.Inbox.IsProcessed(ctx, msg)
	if e != nil {
		return e
	}
	if done {
		return nil
	}
	bookings, e := u.Bookings.GetByEventAndStatus(ctx, model.EventID(eventID), model.BookingStatusPaid)
	if e != nil {
		return e
	}
	for _, b := range bookings {
		raw, e := json.Marshal(map[string]any{"booking_id": uuid.UUID(b.ID).String(), "user_id": uuid.UUID(b.UserID).String(), "event_id": eventID.String(), "amount": b.TotalPrice, "reason": "event_cancelled", "idempotency_key": uuid.UUID(b.ID).String(), "requested_at": time.Now().UTC()})
		if e != nil {
			return e
		}
		if e = u.Bookings.UpdateWithOutbox(ctx, b, ports.NewOutbox(ports.OutboxBookingRefundRequest, raw)); e != nil {
			return e
		}
	}
	return u.Repo.CompleteRequest(ctx, msg, nil)
}

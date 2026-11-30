package httpadapter

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	model "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type paymentWebhook struct {
	PaymentID string      `json:"payment_id"`
	Reference string      `json:"reference"`
	Amount    json.Number `json:"amount"`
	Status    string      `json:"status"`
	Timestamp string      `json:"timestamp"`
}

func pythonCanonical(raw []byte) ([]byte, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		encodedKey, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, payload[key]); err != nil {
			return nil, err
		}
		parts = append(parts, string(encodedKey)+": "+compact.String())
	}
	return []byte("{" + strings.Join(parts, ", ") + "}"), nil
}

func webhookSignature(raw []byte, secret string) (string, error) {
	canonical, err := pythonCanonical(raw)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(canonical)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid webhook body")
		return
	}
	expected, err := webhookSignature(raw, s.cfg.WebhookSecret)
	if err != nil || !hmac.Equal([]byte(expected), []byte(strings.TrimSpace(r.Header.Get("X-Signature")))) {
		writeError(w, http.StatusForbidden, "invalid payment signature")
		return
	}
	var event paymentWebhook
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&event); err != nil || event.PaymentID == "" || event.Reference == "" || event.Status == "" || event.Amount == "" {
		writeError(w, http.StatusBadRequest, "invalid payment event")
		return
	}
	if event.Status != "paid" {
		writeError(w, http.StatusBadRequest, "unsupported payment status")
		return
	}
	headerPaymentID, err := uuid.Parse(r.Header.Get("X-Payment-ID"))
	paymentID, parseErr := uuid.Parse(event.PaymentID)
	if err != nil || parseErr != nil || headerPaymentID != paymentID {
		writeError(w, http.StatusBadRequest, "payment ID does not match")
		return
	}
	amount, err := strconv.ParseFloat(event.Amount.String(), 64)
	if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
		writeError(w, http.StatusBadRequest, "invalid payment amount")
		return
	}
	if event.Timestamp != "" {
		if _, err := time.Parse(time.RFC3339, event.Timestamp); err != nil {
			if _, legacyErr := time.Parse("2006-01-02T15:04:05", event.Timestamp); legacyErr != nil {
				writeError(w, http.StatusBadRequest, "invalid payment timestamp")
				return
			}
		}
	}
	s.applyPaidWebhook(w, r, paymentID, event, amount)
}

func (s *Server) applyPaidWebhook(w http.ResponseWriter, r *http.Request, paymentID uuid.UUID, event paymentWebhook, amount float64) {
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not process payment")
		return
	}
	defer tx.Rollback()
	var bookingIDRaw string
	err = tx.QueryRowContext(ctx, `SELECT booking_id::text FROM booking_payments WHERE gateway_payment_id = $1`, paymentID).Scan(&bookingIDRaw)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "payment not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load payment")
		return
	}
	bookingID, err := uuid.Parse(bookingIDRaw)
	if err != nil || event.Reference != bookingID.String() {
		writeError(w, http.StatusBadRequest, "payment reference does not match booking")
		return
	}
	var ownerIDRaw, eventIDRaw, bookingStatus string
	var total int64
	var expiresAt time.Time
	err = tx.QueryRowContext(ctx, `
		SELECT buyer_id::text, event_id::text, status, total, hold_expires_at
		FROM orders WHERE id = $1 FOR UPDATE`, bookingID).
		Scan(&ownerIDRaw, &eventIDRaw, &bookingStatus, &total, &expiresAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load booking")
		return
	}
	ownerID, ownerErr := uuid.Parse(ownerIDRaw)
	eventID, eventErr := uuid.Parse(eventIDRaw)
	if ownerErr != nil || eventErr != nil {
		writeError(w, http.StatusInternalServerError, "invalid booking data")
		return
	}
	var internalID, status string
	var expectedAmount int64
	err = tx.QueryRowContext(ctx, `
		SELECT id::text, amount, status
		FROM booking_payments WHERE gateway_payment_id = $1 FOR UPDATE`, paymentID).
		Scan(&internalID, &expectedAmount, &status)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not lock payment")
		return
	}
	if amount != float64(expectedAmount) {
		writeError(w, http.StatusBadRequest, "payment amount does not match booking")
		return
	}
	if status == "paid" || status == "late_paid" {
		if err := tx.Commit(); err != nil {
			writeError(w, http.StatusInternalServerError, "could not acknowledge duplicate payment")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"received": true, "duplicate": true})
		return
	}
	if status != "pending" {
		writeError(w, http.StatusConflict, "payment is not pending")
		return
	}
	booking := &model.Booking{
		ID: model.BookingID(bookingID), UserID: model.UserID(ownerID), EventID: model.EventID(eventID),
		Status: model.BookingStatus(bookingStatus), TotalPrice: model.Money(total), ExpiresAt: expiresAt,
	}
	now := time.Now().UTC()
	if err := booking.Pay(now); err != nil {
		if errors.Is(err, model.ErrBookingExpired) {
			if _, dbErr := tx.ExecContext(ctx, `UPDATE orders SET status = 'failed' WHERE id = $1 AND status = 'pending'`, bookingID); dbErr != nil {
				writeError(w, http.StatusInternalServerError, "could not expire late booking")
				return
			}
			if _, dbErr := tx.ExecContext(ctx, `
				UPDATE event_seats SET status = 'free', expires_at = NULL, reserved_order_id = NULL
				WHERE reserved_order_id = $1 AND status = 'booked' AND expires_at <= $2`, bookingID, now); dbErr != nil {
				writeError(w, http.StatusInternalServerError, "could not release expired seats")
				return
			}
		}
		if _, dbErr := tx.ExecContext(ctx, `UPDATE booking_payments SET status = 'late_paid', updated_at = now() WHERE id = $1`, internalID); dbErr != nil {
			writeError(w, http.StatusInternalServerError, "could not record late payment")
			return
		}
		if err := tx.Commit(); err != nil {
			writeError(w, http.StatusInternalServerError, "could not record late payment")
			return
		}
		log.Printf("AcquireMock paid after booking became unpayable: payment=%s booking=%s; manual refund/reconciliation required", paymentID, bookingID)
		writeJSON(w, http.StatusOK, map[string]any{"received": true, "booking_confirmed": false, "reason": "booking is no longer payable"})
		return
	}
	var seatCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM order_items WHERE order_id = $1`, bookingID).Scan(&seatCount); err != nil || seatCount == 0 {
		writeError(w, http.StatusInternalServerError, "booking has no seats")
		return
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE event_seats s SET status = 'occupy', expires_at = NULL, reserved_order_id = NULL
		FROM order_items oi
		WHERE oi.order_id = $1 AND oi.seat_id = s.id
		  AND s.status = 'booked' AND s.reserved_order_id = $1 AND s.expires_at > $2`, bookingID, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not confirm reserved seats")
		return
	}
	updatedSeats, err := result.RowsAffected()
	if err != nil || updatedSeats != int64(seatCount) {
		writeError(w, http.StatusConflict, "booking seats are no longer reserved")
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tickets (order_item_id) SELECT id FROM order_items WHERE order_id = $1 ON CONFLICT (order_item_id) DO NOTHING`, bookingID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not issue tickets")
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE orders SET status = $2 WHERE id = $1`, bookingID, string(booking.Status)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not confirm booking")
		return
	}
	payload, _ := json.Marshal(map[string]any{"booking_id": bookingID.String(), "buyer_id": ownerID.String(), "amount": total, "currency": "RUB"})
	if _, err := tx.ExecContext(ctx, `INSERT INTO outbox (message_id, message_type, payload) VALUES ($1, 'booking.paid', $2::jsonb)`, uuid.New(), string(payload)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not record booking event")
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE booking_payments SET status = 'paid', updated_at = now() WHERE id = $1`, internalID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not confirm payment")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not commit payment")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "booking_confirmed": true})
}

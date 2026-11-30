package httpadapter

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

type invoiceRequest struct {
	Amount      int64  `json:"amount"`
	Reference   string `json:"reference"`
	WebhookURL  string `json:"webhookUrl"`
	RedirectURL string `json:"redirectUrl"`
}

type invoiceResponse struct {
	PageURL string `json:"pageUrl"`
}

func (s *Server) createPayment(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	if err := s.expireBookings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not refresh expired bookings")
		return
	}
	bookingID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid booking ID")
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start payment")
		return
	}
	defer tx.Rollback()
	var ownerID uuid.UUID
	var status string
	var amount int64
	var expiresAt time.Time
	err = tx.QueryRowContext(ctx, `SELECT buyer_id, status, total, hold_expires_at FROM orders WHERE id = $1 FOR UPDATE`, bookingID).
		Scan(&ownerID, &status, &amount, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load booking")
		return
	}
	if ownerID != userID {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}
	if status == "paid" {
		writeError(w, http.StatusConflict, "booking is already paid")
		return
	}
	if status != "pending" || !expiresAt.After(time.Now().UTC()) {
		writeError(w, http.StatusConflict, "booking is no longer payable")
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE booking_payments SET status = 'failed', updated_at = now() WHERE booking_id = $1 AND status = 'creating' AND created_at < now() - interval '16 minutes'`, bookingID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not recover a previous payment attempt")
		return
	}
	var existingID, existingStatus string
	var existingURL sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT id::text, status, checkout_url
		FROM booking_payments
		WHERE booking_id = $1 AND status IN ('creating', 'pending')
		ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, bookingID).Scan(&existingID, &existingStatus, &existingURL)
	if err == nil {
		if err := tx.Commit(); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read active payment")
			return
		}
		if existingStatus == "pending" && existingURL.Valid {
			writeJSON(w, http.StatusOK, map[string]string{"page_url": existingURL.String})
			return
		}
		writeError(w, http.StatusConflict, "payment creation is already in progress")
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusInternalServerError, "could not check existing payments")
		return
	}
	internalID := uuid.New()
	if _, err := tx.ExecContext(ctx, `INSERT INTO booking_payments (id, booking_id, amount, status) VALUES ($1, $2, $3, 'creating')`, internalID, bookingID, amount); err != nil {
		writeError(w, http.StatusConflict, "another payment is already being created")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not reserve payment")
		return
	}

	redirectURL := strings.TrimRight(s.cfg.PublicAppURL, "/")
	if redirectURL == "" {
		redirectURL = "http://localhost:8080"
	}
	payload, err := json.Marshal(invoiceRequest{
		Amount: amount, Reference: bookingID.String(), WebhookURL: s.cfg.WebhookURL,
		RedirectURL: redirectURL + "/?booking_id=" + url.QueryEscape(bookingID.String()),
	})
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusInternalServerError, "could not create invoice")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.cfg.GatewayURL, "/")+"/api/create-invoice", bytes.NewReader(payload))
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusInternalServerError, "could not create invoice")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusBadGateway, "payment service unavailable")
		return
	}
	defer resp.Body.Close()
	var invoice invoiceResponse
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&invoice) != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusBadGateway, "payment service rejected invoice")
		return
	}
	checkoutURL, err := canonicalGatewayURL(invoice.PageURL, s.cfg.PublicGatewayURL)
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusBadGateway, "invalid checkout URL from payment service")
		return
	}
	parsedCheckout, _ := url.Parse(checkoutURL)
	gatewayPaymentID, err := uuid.Parse(strings.TrimPrefix(parsedCheckout.Path, "/checkout/"))
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusBadGateway, "invalid payment ID from payment service")
		return
	}
	result, err := s.db.ExecContext(ctx, `UPDATE booking_payments SET gateway_payment_id = $2, checkout_url = $3, status = 'pending', updated_at = now() WHERE id = $1 AND status = 'creating'`, internalID, gatewayPaymentID, checkoutURL)
	if err != nil {
		s.failPayment(ctx, internalID)
		writeError(w, http.StatusInternalServerError, "could not save payment")
		return
	}
	updated, err := result.RowsAffected()
	if err != nil || updated != 1 {
		writeError(w, http.StatusInternalServerError, "could not confirm payment setup")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"page_url": checkoutURL})
}

func (s *Server) failPayment(_ context.Context, id uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := s.db.ExecContext(ctx, `UPDATE booking_payments SET status = 'failed', updated_at = now() WHERE id = $1 AND status = 'creating'`, id)
	if err != nil {
		// A stuck "creating" row is rejected safely on the next retry and is
		// visible for manual recovery instead of silently starting a duplicate.
		log.Printf("could not mark payment %s failed: %v", id, err)
	}
}

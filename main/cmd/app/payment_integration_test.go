//go:build integration

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/config"
)

func TestCheckoutViaHTTP(t *testing.T) {
	dsn := os.Getenv("PAYMENT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set PAYMENT_TEST_DATABASE_URL to an empty test database")
	}
	ctx := context.Background()
	pool, err := postgres.NewPoolFromDSN(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	paths, err := filepath.Glob("../../infra/postgres/migrations/*.up.sql")
	require.NoError(t, err)
	require.NotEmpty(t, paths)
	for _, path := range paths {
		sql, err := os.ReadFile(path)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, string(sql))
		require.NoError(t, err)
	}
	var userID, otherID, eventID, seatID string
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM users WHERE name='ivan.cl'`).Scan(&userID))
	require.NoError(t, pool.QueryRow(ctx, `SELECT id::text FROM users WHERE name='maria.cl'`).Scan(&otherID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO events (owner_id,title,starts_at,ends_at)
		SELECT id,'Checkout test',now()+interval '1 day',now()+interval '25 hours'
		FROM users WHERE name='olga.ow' RETURNING id::text`).Scan(&eventID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO event_seats (event_id,row_label,seat_number,price)
		VALUES ($1,'A',1,1500) RETURNING id::text`, eventID).Scan(&seatID))

	const paymentID = "84949f93-29c8-4ed0-b261-64e560e8d504"
	const secret = "test-webhook-secret"
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/create-invoice" {
			t.Errorf("unexpected provider path %s", r.URL.Path)
		}
		var invoice struct {
			Amount int64 `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&invoice); err != nil || invoice.Amount != 1500 {
			t.Errorf("provider invoice %+v, error %v", invoice, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"pageUrl": "/checkout/" + paymentID})
	}))
	defer gateway.Close()
	app, err := newHTTPServer(config.Config{Payment: config.Payment{
		BaseURL: gateway.URL, WebhookURL: "http://app/webhook/acquiremock", ReturnURL: "http://ui/my-bookings", WebhookSecret: secret, Currency: "RUB",
	}}, pool, nil)
	require.NoError(t, err)
	request := func(method, path, user, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-User-Id", user)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := request(http.MethodPost, "/api/v1/bookings", userID, fmt.Sprintf(`{"event_id":%q,"seat_ids":[%q]}`, eventID, seatID))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var booked dto.BookingResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &booked))
	payPath := "/api/v1/bookings/" + booked.ID + "/pay"
	w = request(http.MethodPost, payPath, otherID, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Zero(t, calls.Load())
	for range 2 {
		w = request(http.MethodPost, payPath, userID, "")
		require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
		var reply dto.BookingResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		require.Equal(t, "pending", reply.Status)
		require.Equal(t, gateway.URL+"/checkout/"+paymentID, reply.CheckoutURL)
	}
	require.EqualValues(t, 1, calls.Load())
	_, err = pool.Exec(ctx, `UPDATE orders SET total=1000 WHERE id=$1`, booked.ID)
	require.ErrorContains(t, err, "order total is fixed")

	payload := fmt.Sprintf(`{"amount": 1500.0, "payment_id": %q, "reference": %q, "status": "paid"}`, paymentID, booked.ID)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(mac, payload)
	for range 2 {
		r := httptest.NewRequest(http.MethodPost, "/webhook/acquiremock", strings.NewReader(payload))
		r.Header.Set("X-Payment-ID", paymentID)
		r.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
		w = httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	}
	w = request(http.MethodGet, "/api/v1/bookings", userID, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var orders []dto.BookingResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &orders))
	require.Len(t, orders, 1)
	require.Equal(t, "paid", orders[0].Status)
	require.True(t, orders[0].RefundSimulated)
	refundPath := "/api/v1/bookings/" + booked.ID + "/refund"
	w = request(http.MethodPost, refundPath, otherID, "")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	w = request(http.MethodPost, refundPath, userID, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var refunded dto.BookingResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refunded))
	require.Equal(t, "refunded", refunded.Status)
	require.True(t, refunded.RefundSimulated)
	w = request(http.MethodPost, refundPath, userID, "")
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	var refunds, requests int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE message_type='booking.refund.confirmed'`).Scan(&refunds))
	require.Equal(t, 1, refunds)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE message_type='booking.refund.request'`).Scan(&requests))
	require.Zero(t, requests)
	var status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM tickets`).Scan(&status))
	require.Equal(t, "refunded", status)
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM event_seats WHERE id=$1`, seatID).Scan(&status))
	require.Equal(t, "free", status)
	require.EqualValues(t, 1, calls.Load())
}

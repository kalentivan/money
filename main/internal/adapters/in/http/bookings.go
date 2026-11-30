package httpadapter

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/google/uuid"
	model "gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

type createBookingRequest struct {
	EventID string   `json:"event_id"`
	SeatIDs []string `json:"seat_ids"`
}

func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	var input createBookingRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	eventID, err := uuid.Parse(input.EventID)
	if err != nil || len(input.SeatIDs) == 0 || len(input.SeatIDs) > 10 {
		writeError(w, http.StatusBadRequest, "choose an event and between 1 and 10 seats")
		return
	}
	seatIDs := make([]uuid.UUID, len(input.SeatIDs))
	seen := make(map[uuid.UUID]struct{}, len(input.SeatIDs))
	for i, raw := range input.SeatIDs {
		seatID, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid seat ID")
			return
		}
		if _, duplicate := seen[seatID]; duplicate {
			writeError(w, http.StatusBadRequest, "duplicate seat ID")
			return
		}
		seen[seatID] = struct{}{}
		seatIDs[i] = seatID
	}
	sort.Slice(seatIDs, func(i, j int) bool { return seatIDs[i].String() < seatIDs[j].String() })
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start booking")
		return
	}
	defer tx.Rollback()
	var eventStatus string
	var eventStarts time.Time
	if err := tx.QueryRowContext(ctx, `SELECT status, starts_at FROM events WHERE id = $1 FOR SHARE`, eventID).Scan(&eventStatus, &eventStarts); err != nil {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	now := time.Now().UTC()
	if eventStatus != "planned" || !eventStarts.After(now) {
		writeError(w, http.StatusConflict, "event is not available for booking")
		return
	}
	seats := make([]model.Seat, 0, len(seatIDs))
	for _, seatID := range seatIDs {
		var dbEventID, row, status string
		var number int
		var price int64
		var expires sql.NullTime
		err := tx.QueryRowContext(ctx, `
			SELECT event_id::text, row_label, seat_number, price, status, expires_at
			FROM event_seats WHERE id = $1 FOR UPDATE`, seatID).Scan(&dbEventID, &row, &number, &price, &status, &expires)
		if err != nil {
			writeError(w, http.StatusConflict, "one or more selected seats are unavailable")
			return
		}
		seatEventID, err := uuid.Parse(dbEventID)
		if err != nil || seatEventID != eventID {
			writeError(w, http.StatusBadRequest, "selected seats must belong to the chosen event")
			return
		}
		if status == string(model.SeatStatusBooked) && expires.Valid && !expires.Time.After(now) {
			status = string(model.SeatStatusFree)
		}
		if status != string(model.SeatStatusFree) || price <= 0 {
			writeError(w, http.StatusConflict, "one or more selected seats are unavailable")
			return
		}
		seats = append(seats, model.Seat{
			ID: model.SeatID(seatID), EventID: model.EventID(eventID), Row: row,
			Number: strconv.Itoa(number), Price: model.Money(price), Status: model.SeatStatusFree,
		})
	}
	booking, err := model.NewBooking(model.UserID(userID), model.EventID(eventID), seats, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not create booking")
		return
	}
	bookingID := uuid.UUID(booking.ID)
	if _, err := tx.ExecContext(ctx, `INSERT INTO orders (id, buyer_id, event_id, status, total, hold_expires_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		bookingID, userID, eventID, string(booking.Status), int64(booking.TotalPrice), booking.ExpiresAt); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save booking")
		return
	}
	for _, seatID := range seatIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE event_seats SET status = 'booked', expires_at = $2, reserved_order_id = $3 WHERE id = $1`, seatID, booking.ExpiresAt, bookingID); err != nil {
			writeError(w, http.StatusInternalServerError, "could not reserve seats")
			return
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_items (order_id, seat_id) VALUES ($1, $2)`, bookingID, seatID); err != nil {
			writeError(w, http.StatusInternalServerError, "could not save booking seats")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save booking")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": bookingID.String(), "event_id": eventID.String(), "total": int64(booking.TotalPrice),
		"status": string(booking.Status), "expires_at": booking.ExpiresAt,
	})
}

func (s *Server) expireBookings(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, buyer_id, total
		FROM orders
		WHERE status = 'pending' AND hold_expires_at <= now()
		ORDER BY hold_expires_at
		FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	type expiredOrder struct {
		id      uuid.UUID
		buyerID uuid.UUID
		total   int64
	}
	var expired []expiredOrder
	for rows.Next() {
		var order expiredOrder
		if err := rows.Scan(&order.id, &order.buyerID, &order.total); err != nil {
			_ = rows.Close()
			return err
		}
		expired = append(expired, order)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, order := range expired {
		if _, err := tx.ExecContext(ctx, `UPDATE orders SET status = 'failed' WHERE id = $1 AND status = 'pending'`, order.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE event_seats SET status = 'free', expires_at = NULL, reserved_order_id = NULL WHERE reserved_order_id = $1 AND status = 'booked'`, order.id); err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{"booking_id": order.id.String(), "buyer_id": order.buyerID.String(), "amount": order.total})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO outbox (message_id, message_type, payload) VALUES ($1, 'booking.expired', $2::jsonb)`, uuid.New(), string(payload)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

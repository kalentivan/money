package httpadapter

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Config struct {
	GatewayURL       string
	PublicGatewayURL string
	PublicAppURL     string
	WebhookURL       string
	WebhookSecret    string
	DemoAuthEnabled  bool
}

type Server struct {
	db       *sql.DB
	cfg      Config
	client   *http.Client
	sessions map[string]string
	sessionM sync.RWMutex
}

func NewServer(db *sql.DB, cfg Config) *Server {
	return &Server{
		db: db, cfg: cfg,
		client:   &http.Client{Timeout: 8 * time.Second},
		sessions: make(map[string]string),
	}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.index)
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("GET /api/bookings", s.listBookings)
	mux.HandleFunc("POST /api/bookings", s.createBooking)
	mux.HandleFunc("POST /api/bookings/{id}/payment", s.createPayment)
	mux.HandleFunc("POST /webhook", s.webhook)
	if s.cfg.DemoAuthEnabled {
		mux.HandleFunc("POST /auth/demo-login", s.demoLogin)
		mux.HandleFunc("POST /auth/logout", s.logout)
	}
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) demoLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		UserID string `json:"user_id"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	userID, err := uuid.Parse(input.UserID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user_id")
		return
	}
	var role string
	if err := s.db.QueryRowContext(r.Context(), `SELECT role FROM users WHERE id = $1`, userID).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "unknown demo user")
		} else {
			writeError(w, http.StatusInternalServerError, "could not load user")
		}
		return
	}
	if role != "buyer" {
		writeError(w, http.StatusForbidden, "buyer account required")
		return
	}
	token, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	s.sessionM.Lock()
	s.sessions[token] = userID.String()
	s.sessionM.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "ticketing_session", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 12 * 60 * 60})
	writeJSON(w, http.StatusOK, map[string]string{"user_id": userID.String()})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("ticketing_session"); err == nil {
		s.sessionM.Lock()
		delete(s.sessions, c.Value)
		s.sessionM.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "ticketing_session", Value: "", Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) currentUser(r *http.Request) (uuid.UUID, bool) {
	c, err := r.Cookie("ticketing_session")
	if err != nil {
		return uuid.Nil, false
	}
	s.sessionM.RLock()
	id := s.sessions[c.Value]
	s.sessionM.RUnlock()
	userID, err := uuid.Parse(id)
	return userID, err == nil
}

func randomToken(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	if userID, ok := s.currentUser(r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "user_id": userID.String()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request must contain one JSON object")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.cfg.DemoAuthEnabled {
		_, _ = io.WriteString(w, appHTML)
		return
	}
	_, _ = io.WriteString(w, "<!doctype html><html lang=ru><meta charset=utf-8><title>Ticketing</title><p>Ticketing API is running. Demo login is disabled.</p></html>")
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	if err := s.expireBookings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not refresh expired bookings")
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `
		SELECT e.id::text, e.title, e.starts_at,
		       COALESCE(json_agg(json_build_object('id', s.id::text, 'row', s.row_label, 'number', s.seat_number, 'price', s.price))
		         FILTER (WHERE s.id IS NOT NULL), '[]'::json) AS seats
		FROM events e
	LEFT JOIN event_seats s ON s.event_id = e.id AND (s.status = 'free' OR (s.status = 'booked' AND s.expires_at <= now()))
		WHERE e.status = 'planned' AND e.starts_at > now()
		GROUP BY e.id
		ORDER BY e.starts_at
		LIMIT 100`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load events")
		return
	}
	defer rows.Close()
	type eventView struct {
		ID       string          `json:"id"`
		Title    string          `json:"title"`
		StartsAt time.Time       `json:"starts_at"`
		Seats    json.RawMessage `json:"seats"`
	}
	out := make([]eventView, 0)
	for rows.Next() {
		var e eventView
		if err := rows.Scan(&e.ID, &e.Title, &e.StartsAt, &e.Seats); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read events")
			return
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read events")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listBookings(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	if err := s.expireBookings(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not refresh expired bookings")
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `
		SELECT o.id::text, o.event_id::text, e.title, o.status, o.total,
		       o.hold_expires_at, o.created_at,
		       COALESCE(json_agg(t.code) FILTER (WHERE t.code IS NOT NULL), '[]'::json)
		FROM orders o JOIN events e ON e.id = o.event_id
		LEFT JOIN order_items oi ON oi.order_id = o.id
		LEFT JOIN tickets t ON t.order_item_id = oi.id
		WHERE o.buyer_id = $1
		GROUP BY o.id, e.title
		ORDER BY o.created_at DESC
		LIMIT 100`, userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load bookings")
		return
	}
	defer rows.Close()
	type bookingView struct {
		ID         string          `json:"id"`
		EventID    string          `json:"event_id"`
		EventTitle string          `json:"event_title"`
		Status     string          `json:"status"`
		Total      int64           `json:"total"`
		ExpiresAt  time.Time       `json:"expires_at"`
		CreatedAt  time.Time       `json:"created_at"`
		Tickets    json.RawMessage `json:"tickets"`
	}
	result := make([]bookingView, 0)
	for rows.Next() {
		var b bookingView
		if err := rows.Scan(&b.ID, &b.EventID, &b.EventTitle, &b.Status, &b.Total, &b.ExpiresAt, &b.CreatedAt, &b.Tickets); err != nil {
			writeError(w, http.StatusInternalServerError, "could not read bookings")
			return
		}
		result = append(result, b)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not read bookings")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func canonicalGatewayURL(rawURL, publicURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u == nil || !strings.HasPrefix(u.Path, "/checkout/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("unexpected checkout URL")
	}
	path := strings.TrimPrefix(u.Path, "/checkout/")
	if _, err := uuid.Parse(path); err != nil {
		return "", errors.New("invalid gateway payment ID")
	}
	base, err := url.Parse(strings.TrimRight(publicURL, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", errors.New("invalid public gateway URL")
	}
	base.Path = "/checkout/" + path
	base.RawQuery = ""
	base.Fragment = ""
	return base.String(), nil
}

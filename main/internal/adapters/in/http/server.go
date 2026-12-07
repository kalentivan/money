package httpadapter

import (
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/integration"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
)

type Config struct {
	PublicGatewayURL, PublicAppURL, WebhookSecret string
	DemoAuthEnabled, TrustUserHeader              bool
}
type Dependencies struct {
	Create      *booking.CreateUseCase
	Pay         *booking.PayUseCase
	Cancel      *booking.CancelUseCase
	Refund      *booking.RefundUseCase
	Promo       *booking.ApplyPromoCodeUseCase
	EventCreate *event.CreateUseCase
	EventCancel *event.CancelUseCase
	Queries     *integration.Queries
	Payments    *integration.Payments
	Auth        *integration.Auth
	Health      ports.Health
}
type Server struct {
	uc  *Dependencies
	cfg Config
}

func NewServer(uc *Dependencies, cfg Config) *Server { return &Server{uc, cfg} }
func (s *Server) Routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /", s.index)
	m.HandleFunc("GET /health", s.health)
	m.HandleFunc("GET /api/events", s.events)
	m.HandleFunc("POST /api/events", s.createEvent)
	m.HandleFunc("POST /api/events/{id}/cancel", s.cancelEvent)
	m.HandleFunc("GET /api/events/{id}/seats", s.eventSeats)
	m.HandleFunc("GET /api/session", s.session)
	m.HandleFunc("GET /api/bookings", s.listBookings)
	m.HandleFunc("POST /api/bookings", s.createBooking)
	m.HandleFunc("GET /api/bookings/{id}", s.getBooking)
	m.HandleFunc("POST /api/bookings/{id}/payment", s.createPayment)
	m.HandleFunc("GET /api/bookings/{id}/payment", s.paymentStatus)
	m.HandleFunc("GET /api/bookings/{id}/tickets", s.tickets)
	m.HandleFunc("POST /api/bookings/{id}/cancel", s.cancelBooking)
	m.HandleFunc("POST /api/bookings/{id}/refund", s.refundBooking)
	m.HandleFunc("POST /api/bookings/{id}/promo", s.promoBooking)
	m.HandleFunc("POST /webhook", s.webhook)
	if s.cfg.DemoAuthEnabled {
		m.HandleFunc("POST /auth/demo-login", s.demoLogin)
		m.HandleFunc("POST /auth/logout", s.logout)
	}
	return securityHeaders(m)
}
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'")
		if r.Method != "GET" && r.URL.Path != "/webhook" {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, e := url.Parse(origin)
				if e != nil || u.Host != r.Host {
					writeError(w, 403, "cross-origin request rejected")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if e := s.uc.Health.Check(r.Context()); e != nil {
		writeError(w, 503, "database unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, appHTML)
}
func (s *Server) currentUser(r *http.Request) (uuid.UUID, bool) {
	if s.cfg.TrustUserHeader {
		if raw := r.Header.Get("X-User-Id"); raw != "" {
			id, e := uuid.Parse(raw)
			return id, e == nil && id != uuid.Nil
		}
	}
	if s.uc == nil || s.uc.Auth == nil {
		return uuid.Nil, false
	}
	c, e := r.Cookie("ticketing_session")
	if e != nil {
		return uuid.Nil, false
	}
	id, e := s.uc.Auth.Current(r.Context(), c.Value)
	return id, e == nil
}
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	id, ok := s.currentUser(r)
	writeJSON(w, 200, map[string]any{"authenticated": ok, "user_id": id.String()})
}
func (s *Server) demoLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID uuid.UUID `json:"user_id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	token, e := s.uc.Auth.Login(r.Context(), in.UserID)
	if e != nil {
		respondError(w, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ticketing_session", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: 43200})
	writeJSON(w, 200, map[string]string{"user_id": in.UserID.String()})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, e := r.Cookie("ticketing_session"); e == nil {
		if e = s.uc.Auth.Logout(r.Context(), c.Value); e != nil {
			respondError(w, e)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: "ticketing_session", Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(204)
}
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(dst); e != nil {
		writeError(w, 400, "invalid JSON body")
		return false
	}
	if e := d.Decode(new(any)); !errors.Is(e, io.EOF) {
		writeError(w, 400, "expected one JSON object")
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
func respondError(w http.ResponseWriter, e error) {
	status := 409
	switch {
	case errors.Is(e, model.ErrNotFound):
		status = 404
	case errors.Is(e, model.ErrForbidden):
		status = 403
	case errors.Is(e, ports.ErrPaymentMismatch), errors.Is(e, model.ErrInvalidValue):
		status = 400
	default:
		if !isDomainError(e) {
			status = 500
			log.Printf("HTTP application error: %v", e)
		}
	}
	if status == 500 {
		writeError(w, status, "internal server error")
	} else {
		writeError(w, status, e.Error())
	}
}
func isDomainError(e error) bool {
	for _, target := range []error{ports.ErrConflict, model.ErrBookingExpired, model.ErrBookingPay, model.ErrBookingCancel, model.ErrBookingApplyPromo, model.ErrBookingCannotBeCreated, model.ErrBookingNotRefundable, model.ErrTicketCannotBeRefund, model.ErrBookingAlreadyPaid, model.ErrEventAlreadyStarted, booking.ErrActiveBookingsLimitExceeded, booking.ErrEventNotAvailable} {
		if errors.Is(e, target) {
			return true
		}
	}
	return false
}
func authIDs(s *Server, w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	u, ok := s.currentUser(r)
	if !ok {
		writeError(w, 401, "login required")
		return uuid.Nil, uuid.Nil, false
	}
	id, e := uuid.Parse(r.PathValue("id"))
	if e != nil {
		writeError(w, 400, "invalid booking ID")
		return uuid.Nil, uuid.Nil, false
	}
	return u, id, true
}
func canonicalGatewayURL(raw, public string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u == nil || !strings.HasPrefix(u.Path, "/checkout/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("unexpected checkout URL")
	}
	id, e := uuid.Parse(strings.TrimPrefix(u.Path, "/checkout/"))
	if e != nil {
		return "", e
	}
	b, e := url.Parse(public)
	if e != nil || b.Host == "" {
		return "", errors.New("invalid public URL")
	}
	b.Path = "/checkout/" + id.String()
	return b.String(), nil
}

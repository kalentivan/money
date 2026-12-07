package httpadapter

import (
	"errors"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"net/http"
	"time"
)

func (s *Server) createPayment(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	if _, e := s.uc.Pay.Execute(r.Context(), booking.PayInput{UserID: model.UserID(u), BookingID: model.BookingID(id)}); e != nil {
		respondError(w, e)
		return
	}
	// The durable request is consumed asynchronously; waiting is only a UI convenience.
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		p, e := s.uc.Queries.Payment(r.Context(), u, id)
		if e != nil && !errors.Is(e, model.ErrNotFound) {
			respondError(w, e)
			return
		}
		if e == nil && p.PageURL != "" {
			writeJSON(w, 200, p)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			writeJSON(w, 202, map[string]string{"status": "creating", "status_url": "/api/bookings/" + id.String() + "/payment"})
			return
		case <-tick.C:
		}
	}
}
func (s *Server) paymentStatus(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	p, e := s.uc.Queries.Payment(r.Context(), u, id)
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 200, p)
}

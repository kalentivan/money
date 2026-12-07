package httpadapter

import (
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"net/http"
	"time"
)

type seatView struct {
	ID     string           `json:"id"`
	Row    string           `json:"row"`
	Number string           `json:"number"`
	Price  model.Money      `json:"price"`
	Status model.SeatStatus `json:"status"`
}
type eventView struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	StartsAt time.Time  `json:"starts_at"`
	Seats    []seatView `json:"seats"`
}

func eventDTO(e *model.Event) eventView {
	v := eventView{uuid.UUID(e.ID).String(), e.Title, e.StartTime, make([]seatView, 0)}
	for _, s := range e.Seats {
		if s.Status == model.SeatStatusFree {
			v.Seats = append(v.Seats, seatView{uuid.UUID(s.ID).String(), s.Row, s.Number, s.Price, s.Status})
		}
	}
	return v
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	es, e := s.uc.Queries.EventsList(r.Context())
	if e != nil {
		respondError(w, e)
		return
	}
	out := make([]eventView, 0, len(es))
	for _, ev := range es {
		out = append(out, eventDTO(ev))
	}
	writeJSON(w, 200, out)
}
func (s *Server) eventSeats(w http.ResponseWriter, r *http.Request) {
	id, e := uuid.Parse(r.PathValue("id"))
	if e != nil {
		writeError(w, 400, "invalid event ID")
		return
	}
	events, e := s.uc.Queries.EventsList(r.Context())
	if e != nil {
		respondError(w, e)
		return
	}
	for _, ev := range events {
		if uuid.UUID(ev.ID) == id {
			writeJSON(w, 200, eventDTO(ev).Seats)
			return
		}
	}
	respondError(w, model.ErrNotFound)
}

type bookingView struct {
	ID         string              `json:"id"`
	EventID    string              `json:"event_id"`
	EventTitle string              `json:"event_title"`
	Status     model.BookingStatus `json:"status"`
	Total      model.Money         `json:"total"`
	ExpiresAt  time.Time           `json:"expires_at"`
	CreatedAt  time.Time           `json:"created_at"`
	Tickets    []string            `json:"tickets"`
}

func bookingDTO(b *model.Booking) bookingView {
	return bookingView{uuid.UUID(b.ID).String(), uuid.UUID(b.EventID).String(), uuid.UUID(b.EventID).String(), b.Status, b.TotalPrice, b.ExpiresAt, b.CreatedAt, []string{}}
}
func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeError(w, 401, "login required")
		return
	}
	var in struct {
		EventID uuid.UUID   `json:"event_id"`
		SeatIDs []uuid.UUID `json:"seat_ids"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if len(in.SeatIDs) == 0 || len(in.SeatIDs) > 10 {
		writeError(w, 400, "choose 1 to 10 seats")
		return
	}
	ids := make([]model.SeatID, len(in.SeatIDs))
	for i, id := range in.SeatIDs {
		ids[i] = model.SeatID(id)
	}
	b, e := s.uc.Create.Execute(r.Context(), booking.CreateInput{UserID: model.UserID(u), EventID: model.EventID(in.EventID), SeatIDs: ids})
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 201, bookingDTO(b))
}
func (s *Server) listBookings(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeError(w, 401, "login required")
		return
	}
	bs, e := s.uc.Queries.List(r.Context(), u)
	if e != nil {
		respondError(w, e)
		return
	}
	events, e := s.uc.Queries.EventsList(r.Context())
	if e != nil {
		respondError(w, e)
		return
	}
	titles := map[model.EventID]string{}
	for _, ev := range events {
		titles[ev.ID] = ev.Title
	}
	out := make([]bookingView, 0, len(bs))
	for _, b := range bs {
		v := bookingDTO(b)
		if title := titles[b.EventID]; title != "" {
			v.EventTitle = title
		}
		ts, e := s.uc.Queries.Tickets(r.Context(), u, uuid.UUID(b.ID))
		if e != nil {
			respondError(w, e)
			return
		}
		for _, t := range ts {
			if t.Status == model.TicketStatusValid {
				v.Tickets = append(v.Tickets, t.Code)
			}
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}
func (s *Server) getBooking(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	b, e := s.uc.Queries.Owned(r.Context(), u, id)
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 200, bookingDTO(b))
}
func (s *Server) tickets(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	ts, e := s.uc.Queries.Tickets(r.Context(), u, id)
	if e != nil {
		respondError(w, e)
		return
	}
	out := make([]map[string]any, 0, len(ts))
	for _, t := range ts {
		out = append(out, map[string]any{"id": uuid.UUID(t.ID).String(), "code": t.Code, "seat_id": uuid.UUID(t.SeatID).String(), "status": t.Status})
	}
	writeJSON(w, 200, out)
}
func (s *Server) cancelBooking(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	b, e := s.uc.Cancel.Execute(r.Context(), booking.CancelInput{UserID: model.UserID(u), BookingID: model.BookingID(id)})
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 200, bookingDTO(b))
}
func (s *Server) refundBooking(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	b, e := s.uc.Refund.Execute(r.Context(), booking.RefundInput{UserID: model.UserID(u), BookingID: model.BookingID(id)})
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 202, bookingDTO(b))
}
func (s *Server) promoBooking(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	b, e := s.uc.Promo.Execute(r.Context(), booking.ApplyPromoCodeInput{UserID: model.UserID(u), BookingID: model.BookingID(id), PromoCode: in.Code})
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 200, bookingDTO(b))
}

package httpadapter

import (
	"github.com/google/uuid"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
	"net/http"
	"time"
)

func (s *Server) createEvent(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		writeError(w, 401, "login required")
		return
	}
	var in struct {
		Title       string      `json:"title"`
		Description string      `json:"description"`
		Start       time.Time   `json:"starts_at"`
		Minutes     int64       `json:"duration_minutes"`
		Capacity    int         `json:"capacity"`
		Price       model.Money `json:"base_price"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Minutes <= 0 || in.Minutes > 10080 {
		writeError(w, 400, "invalid duration")
		return
	}
	id, e := s.uc.EventCreate.Execute(r.Context(), event.CreateInput{OwnerID: model.UserID(u), Title: in.Title, Description: in.Description, StartTime: in.Start, Duration: time.Duration(in.Minutes) * time.Minute, Capacity: in.Capacity, BasePrice: in.Price})
	if e != nil {
		respondError(w, e)
		return
	}
	writeJSON(w, 201, map[string]string{"id": uuid.UUID(id).String()})
}
func (s *Server) cancelEvent(w http.ResponseWriter, r *http.Request) {
	u, id, ok := authIDs(s, w, r)
	if !ok {
		return
	}
	if e := s.uc.EventCancel.Execute(r.Context(), event.CancelInput{OwnerID: model.UserID(u), EventID: model.EventID(id)}); e != nil {
		respondError(w, e)
		return
	}
	w.WriteHeader(204)
}

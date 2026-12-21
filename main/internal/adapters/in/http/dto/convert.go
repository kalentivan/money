package dto

import (
	"time"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func SeatsFromModel(seats []model.Seat) []SeatResponse {
	out := make([]SeatResponse, 0, len(seats))
	for i := range seats {
		seat := &seats[i]
		out = append(out, SeatResponse{
			ID:          uuid.UUID(seat.ID).String(),
			Row:         seat.Row,
			Number:      seat.Number,
			Price:       int64(seat.Price),
			Status:      string(seat.Status),
			BookedUntil: seat.BookedUntil,
		})
	}
	return out
}

func SeatsFromModelPtr(seats []*model.Seat) []SeatResponse {
	out := make([]SeatResponse, 0, len(seats))
	for _, seat := range seats {
		if seat == nil {
			continue
		}
		out = append(out, SeatResponse{
			ID:          uuid.UUID(seat.ID).String(),
			Row:         seat.Row,
			Number:      seat.Number,
			Price:       int64(seat.Price),
			Status:      string(seat.Status),
			BookedUntil: seat.BookedUntil,
		})
	}
	return out
}

func EventClientFromModel(event *model.Event) EventClientResponse {
	return EventClientResponse{
		ID:          uuid.UUID(event.ID).String(),
		Title:       event.Title,
		Description: event.Description,
		StartTime:   event.StartTime,
		DurationSec: int64(event.Duration / time.Second),
		Capacity:    event.Capacity,
		Status:      string(event.Status),
		Seats:       SeatsFromModelPtr(event.Seats),
	}
}

func EventOwnerFromModel(event *model.Event) EventOwnerResponse {
	return EventOwnerResponse{
		ID:          uuid.UUID(event.ID).String(),
		OwnerID:     uuid.UUID(event.OwnerID).String(),
		Title:       event.Title,
		Description: event.Description,
		StartTime:   event.StartTime,
		DurationSec: int64(event.Duration / time.Second),
		Capacity:    event.Capacity,
		Status:      string(event.Status),
		Seats:       SeatsFromModelPtr(event.Seats),
	}
}

// EventAfishaFromModel строит краткую проекцию афиши: только свободные места
// участвуют в расчёте available_seats и min_price.
func EventAfishaFromModel(events []*model.Event, total, limit, offset int) EventAfishaResponse {
	out := EventAfishaResponse{
		Events: make([]EventAfishaItem, 0, len(events)),
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}
	for _, event := range events {
		if event == nil {
			continue
		}

		var minPrice int64
		availableSeats := 0
		for _, seat := range event.Seats {
			if seat == nil || seat.Status != model.SeatStatusFree {
				continue
			}
			availableSeats++
			price := int64(seat.Price)
			if availableSeats == 1 || price < minPrice {
				minPrice = price
			}
		}

		out.Events = append(out.Events, EventAfishaItem{
			ID:             uuid.UUID(event.ID).String(),
			Title:          event.Title,
			Description:    event.Description,
			StartTime:      event.StartTime,
			DurationSec:    int64(event.Duration / time.Second),
			Capacity:       event.Capacity,
			MinPrice:       minPrice,
			AvailableSeats: availableSeats,
		})
	}
	return out
}

func BookingFromModel(booking *model.Booking) BookingResponse {
	return BookingResponse{
		ID:              uuid.UUID(booking.ID).String(),
		UserID:          uuid.UUID(booking.UserID).String(),
		EventID:         uuid.UUID(booking.EventID).String(),
		Seats:           SeatsFromModel(booking.Seats),
		Status:          string(booking.Status),
		TotalPrice:      int64(booking.TotalPrice),
		ExpiresAt:       booking.ExpiresAt,
		PromoCode:       booking.PromoCode,
		DiscountPercent: booking.DiscountPercent,
		CreatedAt:       booking.CreatedAt,
	}
}

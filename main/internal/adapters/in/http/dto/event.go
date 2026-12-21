package dto

import "time"

// CreateEventRequest — тело запроса создания мероприятия.
type CreateEventRequest struct {
	Title       string    `json:"title" example:"Ночь электронной музыки"`
	Description string    `json:"description" example:"Фестиваль в парке"`
	StartTime   time.Time `json:"start_time" example:"2027-06-01T19:00:00Z"`
	DurationSec int64     `json:"duration_sec" example:"7200" minimum:"1"`
	Capacity    int       `json:"capacity" example:"100" minimum:"1"`
	BasePrice   int64     `json:"base_price" example:"2500" minimum:"1"`
}

// EventIDResponse — ответ создания мероприятия.
type EventIDResponse struct {
	ID string `json:"id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
}

// EventAfishaItem — краткая проекция мероприятия в афише (без схемы мест и owner_id).
type EventAfishaItem struct {
	ID             string    `json:"id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
	Title          string    `json:"title" example:"Ночь электронной музыки"`
	Description    string    `json:"description" example:"Фестиваль в парке"`
	StartTime      time.Time `json:"start_time" example:"2027-06-01T19:00:00Z"`
	DurationSec    int64     `json:"duration_sec" example:"7200"`
	Capacity       int       `json:"capacity" example:"100"`
	MinPrice       int64     `json:"min_price" example:"2500"`
	AvailableSeats int       `json:"available_seats" example:"37"`
}

// EventAfishaResponse — страница афиши с метаданными пагинации.
type EventAfishaResponse struct {
	Events []EventAfishaItem `json:"events"`
	Total  int               `json:"total" example:"42"`
	Limit  int               `json:"limit" example:"20"`
	Offset int               `json:"offset" example:"0"`
}

// SeatResponse — представление места.
type SeatResponse struct {
	ID          string     `json:"id" example:"9c1b7a2f-3d4e-4a5b-8c6d-7e8f9a0b1c2d"`
	Row         string     `json:"row" example:"A"`
	Number      string     `json:"number" example:"1"`
	Price       int64      `json:"price" example:"2500"`
	Status      string     `json:"status" example:"free" enums:"free,booked,occupy"`
	BookedUntil *time.Time `json:"booked_until,omitempty"`
}

// EventClientResponse — проекция мероприятия для клиента.
type EventClientResponse struct {
	ID          string         `json:"id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
	Title       string         `json:"title" example:"Ночь электронной музыки"`
	Description string         `json:"description" example:"Фестиваль в парке"`
	StartTime   time.Time      `json:"start_time" example:"2027-06-01T19:00:00Z"`
	DurationSec int64          `json:"duration_sec" example:"7200"`
	Capacity    int            `json:"capacity" example:"100"`
	Status      string         `json:"status" example:"planned" enums:"planned,cancelled,completed"`
	Seats       []SeatResponse `json:"seats"`
}

// EventOwnerResponse — проекция мероприятия для организатора.
type EventOwnerResponse struct {
	ID          string         `json:"id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
	OwnerID     string         `json:"owner_id" example:"1f2e3d4c-5b6a-4789-8abc-0123456789ab"`
	Title       string         `json:"title" example:"Ночь электронной музыки"`
	Description string         `json:"description" example:"Фестиваль в парке"`
	StartTime   time.Time      `json:"start_time" example:"2027-06-01T19:00:00Z"`
	DurationSec int64          `json:"duration_sec" example:"7200"`
	Capacity    int            `json:"capacity" example:"100"`
	Status      string         `json:"status" example:"planned" enums:"planned,cancelled,completed"`
	Seats       []SeatResponse `json:"seats"`
}

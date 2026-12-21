package dto

import "time"

// CreateBookingRequest — тело запроса бронирования мест.
type CreateBookingRequest struct {
	EventID string   `json:"event_id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
	SeatIDs []string `json:"seat_ids" example:"9c1b7a2f-3d4e-4a5b-8c6d-7e8f9a0b1c2d"`
}

// ApplyPromoRequest — тело запроса применения промокода.
type ApplyPromoRequest struct {
	PromoCode string `json:"promo_code" example:"SUMMER10"`
}

// BookingResponse — представление брони её владельцу.
type BookingResponse struct {
	RefundSimulated bool           `json:"refund_simulated,omitempty"`
	CheckoutURL     string         `json:"checkout_url,omitempty"`
	ID              string         `json:"id" example:"7b1c2d3e-4f5a-4b6c-8d9e-0a1b2c3d4e5f"`
	UserID          string         `json:"user_id" example:"1f2e3d4c-5b6a-4789-8abc-0123456789ab"`
	EventID         string         `json:"event_id" example:"3f8a1c2e-5b64-4d9a-9f0e-2a7c1d3e4f56"`
	Seats           []SeatResponse `json:"seats"`
	Status          string         `json:"status" example:"pending" enums:"pending,paid,cancelled,failed,refunded"`
	TotalPrice      int64          `json:"total_price" example:"2500"`
	ExpiresAt       time.Time      `json:"expires_at" example:"2027-05-31T19:10:00Z"`
	PromoCode       string         `json:"promo_code,omitempty" example:"SUMMER10"`
	DiscountPercent int            `json:"discount_percent" example:"10"`
	CreatedAt       time.Time      `json:"created_at" example:"2027-05-31T19:00:00Z"`
}

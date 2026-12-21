// === Event types ===

export type EventStatus = 'planned' | 'cancelled' | 'completed';

export interface Seat {
  id: string;
  row: string;
  number: string;
  price: number;
  status: 'free' | 'booked' | 'occupy';
  booked_until?: string | null;
}

export interface Event {
  id: string;
  title: string;
  description: string;
  start_time: string;
  duration_sec: number;
  capacity: number;
  status: EventStatus;
  seats: Seat[];
  owner_id?: string;
}

export interface EventAfishaItem {
  id: string;
  title: string;
  description: string;
  start_time: string;
  duration_sec: number;
  capacity: number;
  min_price: number;
  available_seats: number;
}

export interface AfishaResponse {
  events: EventAfishaItem[];
  total: number;
  limit: number;
  offset: number;
}

export interface CreateEventRequest {
  title: string;
  description: string;
  start_time: string;
  duration_sec: number;
  capacity: number;
  base_price: number;
}

export interface EventIDResponse {
  id: string;
}

// === Booking types ===

export type BookingStatus = 'pending' | 'paid' | 'cancelled' | 'failed' | 'refunded';

export interface Booking {
  checkout_url?: string;
  refund_simulated?: boolean;
  id: string;
  user_id: string;
  event_id: string;
  seats: Seat[];
  status: BookingStatus;
  total_price: number;
  expires_at: string;
  promo_code?: string;
  discount_percent: number;
  created_at: string;
}

export interface CreateBookingRequest {
  event_id: string;
  seat_ids: string[];
}

export interface ApplyPromoRequest {
  promo_code: string;
}

// === Ticket types (not in API, derived from booking) ===

export type TicketStatus = 'valid' | 'used' | 'refunded';

export interface Ticket {
  id: string;
  seat_id: string;
  seat_row: string;
  seat_number: string;
  status: TicketStatus;
  booking_id: string;
}

// === User types ===

export type Role = 'client' | 'owner' | 'controller';

export interface User {
  id: string;
  name: string;
  role: Role;
}

// === Problem / Error types ===

export interface ProblemDetails {
  type: string;
  title: string;
  status: number;
  detail: string;
  request_id?: string;
  trace_id?: string;
}

// === Organizer types (for dashboard, not in backend yet) ===

export interface OrganizerStats {
  event_id: string;
  event_title: string;
  total_tickets: number;
  sold_tickets: number;
  revenue: number;
  capacity: number;
  fill_rate: number;
}

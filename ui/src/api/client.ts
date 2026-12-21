import axios from 'axios';
import type {
  Event,
  AfishaResponse,
  CreateEventRequest,
  EventIDResponse,
  Booking,
  CreateBookingRequest,
  ApplyPromoRequest,
  ProblemDetails,
} from '../types';

const api = axios.create({
  baseURL: '/api/v1',
  headers: { 'Content-Type': 'application/json' },
});

// Intercept to attach X-User-Id from localStorage
api.interceptors.request.use((config) => {
  const userId = localStorage.getItem('userId');
  if (userId) {
    config.headers['X-User-Id'] = userId;
  }
  return config;
});

api.interceptors.response.use(
  (response) => response,
  (error) => {
    if (error.response?.data) {
      const problem = error.response.data as ProblemDetails;
      return Promise.reject(new Error(problem.detail || problem.title));
    }
    return Promise.reject(error);
  }
);

// === Events ===

export async function getAfisha(limit = 20, offset = 0): Promise<AfishaResponse> {
  const { data } = await api.get<AfishaResponse>('/events', {
    params: { limit, offset },
  });
  return data;
}

export async function getEvent(eventId: string): Promise<Event> {
  const { data } = await api.get<Event>(`/events/${eventId}`);
  return data;
}

export async function createEvent(req: CreateEventRequest): Promise<EventIDResponse> {
  const { data } = await api.post<EventIDResponse>('/events', req);
  return data;
}

export async function cancelEvent(eventId: string): Promise<void> {
  await api.post(`/events/${eventId}/cancel`);
}

// === Bookings ===

export async function listBookings(): Promise<Booking[]> {
  const { data } = await api.get<Booking[]>('/bookings');
  return data;
}

export async function createBooking(req: CreateBookingRequest): Promise<Booking> {
  const { data } = await api.post<Booking>('/bookings', req);
  return data;
}

export async function payBooking(bookingId: string): Promise<Booking> {
  const { data } = await api.post<Booking>(`/bookings/${bookingId}/pay`);
  return data;
}

export async function cancelBooking(bookingId: string): Promise<Booking> {
  const { data } = await api.post<Booking>(`/bookings/${bookingId}/cancel`);
  return data;
}

export async function refundBooking(bookingId: string): Promise<Booking> {
  const { data } = await api.post<Booking>(`/bookings/${bookingId}/refund`);
  return data;
}

export async function applyPromo(bookingId: string, req: ApplyPromoRequest): Promise<Booking> {
  const { data } = await api.post<Booking>(`/bookings/${bookingId}/promo`, req);
  return data;
}

// === User ===

export function setUser(userId: string): void {
  localStorage.setItem('userId', userId);
}

export function getUser(): string | null {
  return localStorage.getItem('userId');
}

export function clearUser(): void {
  localStorage.removeItem('userId');
}

export default api;

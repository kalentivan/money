import type {
  Event,
  EventAfishaItem,
  AfishaResponse,
  CreateEventRequest,
  EventIDResponse,
  Booking,
  CreateBookingRequest,
  ApplyPromoRequest,
  User,
  OrganizerStats,
  Ticket,
} from '../types';
import {
  USERS,
  MOCK_EVENTS,
  MOCK_BOOKINGS,
  MOCK_TICKETS,
  MOCK_STATS,
  delay,
} from '../data/mockData';
import * as realApi from '../api/client';

const userId = () => localStorage.getItem('userId') || '';

// === Real API (when backend is running) ===

const useMock = import.meta.env.VITE_USE_REAL_API !== 'true';

export function isMock(): boolean {
  return useMock;
}

// === Events ===

export async function getAfisha(limit = 20, offset = 0): Promise<AfishaResponse> {
  if (!useMock) {
    return await realApi.getAfisha(limit, offset);
  }
  await delay();
  const allEvents = MOCK_EVENTS;
  const total = allEvents.length;
  const paged = allEvents.slice(offset, offset + limit);
  const events: EventAfishaItem[] = paged.map((e) => ({
    id: e.id,
    title: e.title,
    description: e.description,
    start_time: e.start_time,
    duration_sec: e.duration_sec,
    capacity: e.capacity,
    min_price: Math.min(...e.seats.map((s) => s.price)),
    available_seats: e.seats.filter((s) => s.status === 'free').length,
  }));
  return { events, total, limit, offset };
}

export async function getEvent(eventId: string): Promise<Event> {
  if (!useMock) {
    return await realApi.getEvent(eventId);
  }
  await delay();
  const event = MOCK_EVENTS.find((e) => e.id === eventId);
  if (!event) throw new Error('Event not found');
  return event;
}

export async function createEvent(req: CreateEventRequest): Promise<EventIDResponse> {
  if (!useMock) {
    return realApi.createEvent(req);
  }
  await delay(500);
  const id = crypto.randomUUID();
  const seats = (() => {
    const s: Event['seats'] = [];
    const rows = Math.ceil(req.capacity / 10);
    for (let r = 1; r <= rows; r++) {
      const inRow = r === rows ? req.capacity - (rows - 1) * 10 : 10;
      const label = r <= 26 ? String.fromCharCode(64 + r) : '';
      for (let n = 1; n <= inRow; n++) {
        s.push({ id: `${r}-${n}`, row: label, number: String(n), price: req.base_price, status: 'free' });
      }
    }
    return s;
  })();
  MOCK_EVENTS.unshift({
    id,
    title: req.title,
    description: req.description,
    start_time: req.start_time,
    duration_sec: req.duration_sec,
    capacity: req.capacity,
    status: 'planned',
    owner_id: userId() || '22222222-2222-2222-2222-222222222222',
    seats,
  });
  return { id };
}

export async function cancelEvent(eventId: string): Promise<void> {
  if (!useMock) {
    return realApi.cancelEvent(eventId);
  }
  await delay();
  const event = MOCK_EVENTS.find((e) => e.id === eventId);
  if (event) event.status = 'cancelled';
}

// === Bookings ===

export async function createBooking(req: CreateBookingRequest): Promise<Booking> {
  if (!useMock) {
    return realApi.createBooking(req);
  }
  await delay(400);
  const event = MOCK_EVENTS.find((e) => e.id === req.event_id);
  if (!event) throw new Error('Event not found');

  const seats = req.seat_ids
    .map((sid) => event.seats.find((s) => s.id === sid))
    .filter(Boolean) as typeof event.seats;

  if (seats.length !== req.seat_ids.length) {
    throw new Error('Some seats not found');
  }
  if (seats.some((s) => s.status !== 'free')) {
    throw new Error('One or more seats are not available');
  }

  // Mark seats as booked
  seats.forEach((s) => { s.status = 'booked'; });

  const booking: Booking = {
    id: crypto.randomUUID(),
    user_id: userId() || '11111111-1111-1111-1111-111111111111',
    event_id: req.event_id,
    seats: [...seats],
    status: 'pending',
    total_price: seats.reduce((sum, s) => sum + s.price, 0),
    expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
    discount_percent: 0,
    created_at: new Date().toISOString(),
  };
  MOCK_BOOKINGS.unshift(booking);
  return booking;
}

export async function payBooking(bookingId: string): Promise<Booking> {
  if (!useMock) {
    return realApi.payBooking(bookingId);
  }
  await delay(600);
  const booking = MOCK_BOOKINGS.find((b) => b.id === bookingId);
  if (!booking) throw new Error('Booking not found');
  if (booking.status !== 'pending') throw new Error('Booking not payable');

  booking.status = 'paid';
  booking.seats.forEach((s) => { s.status = 'occupy'; });

  // Regenerate tickets
  MOCK_TICKETS.push(
    ...booking.seats.map((s) => ({
      id: crypto.randomUUID(),
      seat_id: s.id,
      seat_row: s.row,
      seat_number: s.number,
      status: 'valid' as const,
      booking_id: bookingId,
    }))
  );
  return booking;
}

export async function cancelBooking(bookingId: string): Promise<Booking> {
  if (!useMock) {
    return realApi.cancelBooking(bookingId);
  }
  await delay();
  const booking = MOCK_BOOKINGS.find((b) => b.id === bookingId);
  if (!booking) throw new Error('Booking not found');
  if (booking.status !== 'pending') throw new Error('Only pending bookings can be cancelled');

  booking.status = 'cancelled';
  booking.seats.forEach((s) => { s.status = 'free'; });
  return booking;
}

export async function refundBooking(bookingId: string): Promise<Booking> {
  if (!useMock) {
    return realApi.refundBooking(bookingId);
  }
  await delay(600);
  const booking = MOCK_BOOKINGS.find((b) => b.id === bookingId);
  if (!booking) throw new Error('Booking not found');
  if (booking.status !== 'paid') throw new Error('Only paid bookings can be refunded');

  booking.status = 'refunded';
  booking.seats.forEach((s) => { s.status = 'free'; });

  // Mark tickets as refunded
  MOCK_TICKETS.forEach((t) => {
    if (t.booking_id === bookingId && t.status === 'valid') {
      t.status = 'refunded';
    }
  });
  return booking;
}

export async function applyPromo(bookingId: string, req: ApplyPromoRequest): Promise<Booking> {
  if (!useMock) {
    return realApi.applyPromo(bookingId, req);
  }
  await delay(300);
  const booking = MOCK_BOOKINGS.find((b) => b.id === bookingId);
  if (!booking) throw new Error('Booking not found');
  if (booking.status !== 'pending') throw new Error('Promo can only be applied to pending bookings');
  if (booking.promo_code) throw new Error('Promo already applied');

  // 50% chance of success
  const success = Math.random() >= 0.5;
  if (!success) {
    throw new Error('Промокод не найден');
  }

  const discount = [5, 7, 10, 12, 15][Math.floor(Math.random() * 5)];
  booking.promo_code = req.promo_code;
  booking.discount_percent = discount;
  booking.total_price = Math.round(booking.total_price * (100 - discount) / 100);
  return booking;
}

// === User ===

export async function listBookings(): Promise<Booking[]> {
  if (!useMock) return realApi.listBookings();
  return MOCK_BOOKINGS.filter((booking) => booking.user_id === userId());
}

export function getUsers(): User[] {
  if (!useMock) {
    const users: User[] = [];
    if (import.meta.env.VITE_CLIENT_ID) users.push({ id: import.meta.env.VITE_CLIENT_ID, name: 'Покупатель', role: 'client' });
    if (import.meta.env.VITE_OWNER_ID) users.push({ id: import.meta.env.VITE_OWNER_ID, name: 'Организатор', role: 'owner' });
    return users;
  }
  return USERS;
}

// === Tickets ===

export function getTicketsByBooking(bookingId: string): Ticket[] {
  return MOCK_TICKETS.filter((t) => t.booking_id === bookingId);
}

// === Organizer ===

export function getOrganizerStats(): OrganizerStats[] {
  return MOCK_STATS;
}

export function getMyEvents(): Event[] {
  return MOCK_EVENTS.filter((e) => e.owner_id === userId());
}

// === Controller ===

export function getControllerEvents(): Event[] {
  return MOCK_EVENTS.filter((e) => e.status === 'planned');
}

export function checkTicket(code: string): { ticket: Ticket | null; found: boolean } {
  const ticket = MOCK_TICKETS.find((t) => t.id === code);
  if (!ticket) return { ticket: null, found: false };
  return { ticket, found: true };
}

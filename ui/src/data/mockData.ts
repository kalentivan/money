import type { Event, User, Booking, Ticket, OrganizerStats } from '../types';

// === Mock Users ===

const USERS: User[] = [
  { id: '11111111-1111-1111-1111-111111111111', name: 'Покупатель Иван', role: 'client' },
  { id: '22222222-2222-2222-2222-222222222222', name: 'Организатор Анна', role: 'owner' },
  { id: '33333333-3333-3333-3333-333333333333', name: 'Контролёр Пётр', role: 'controller' },
];

// === Mock Events ===

const now = new Date();
const tomorrow = new Date(now.getTime() + 24 * 60 * 60 * 1000);
const nextWeek = new Date(now.getTime() + 7 * 24 * 60 * 60 * 1000);
const nextMonth = new Date(now.getTime() + 30 * 24 * 60 * 60 * 1000);

function generateSeats(count: number, basePrice: number): Event['seats'] {
  const seats: Event['seats'] = [];
  const rows = Math.ceil(count / 10);
  for (let r = 1; r <= rows; r++) {
    const seatsInRow = r === rows ? count - (rows - 1) * 10 : 10;
    const rowLabel = r <= 26 ? String.fromCharCode(64 + r) : String.fromCharCode(64 + Math.ceil(r / 26)) + String.fromCharCode(64 + (r % 26));
    for (let n = 1; n <= seatsInRow; n++) {
      seats.push({
        id: `${r}-${n}`,
        row: rowLabel,
        number: String(n),
        price: basePrice,
        status: 'free',
      });
    }
  }
  return seats;
}

const MOCK_EVENTS: Event[] = [
  {
    id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
    title: 'Ночь электронной музыки',
    description: 'Фестиваль в парке с лучшими DJ города',
    start_time: nextWeek.toISOString(),
    duration_sec: 7200,
    capacity: 50,
    status: 'planned',
    owner_id: '22222222-2222-2222-2222-222222222222',
    seats: generateSeats(50, 2500),
  },
  {
    id: 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
    title: 'Концерт классической музыки',
    description: 'Филармонический оркестр исполняет шедевры Баха и Моцарта',
    start_time: nextMonth.toISOString(),
    duration_sec: 9000,
    capacity: 30,
    status: 'planned',
    owner_id: '22222222-2222-2222-2222-222222222222',
    seats: generateSeats(30, 5000),
  },
  {
    id: 'cccccccc-cccc-cccc-cccc-cccccccccccc',
    title: 'Стендап: Новый год',
    description: 'Лучшие комедианты в новогоднем шоу',
    start_time: new Date(now.getTime() + 3 * 24 * 60 * 60 * 1000).toISOString(),
    duration_sec: 5400,
    capacity: 20,
    status: 'planned',
    owner_id: '22222222-2222-2222-2222-222222222222',
    seats: generateSeats(20, 1500),
  },
  {
    id: 'dddddddd-dddd-dddd-dddd-dddddddddddd',
    title: 'Театр: Гамлет',
    description: 'Классическая постановка в Большом театре',
    start_time: new Date(now.getTime() + 5 * 24 * 60 * 60 * 1000).toISOString(),
    duration_sec: 10800,
    capacity: 40,
    status: 'planned',
    owner_id: '22222222-2222-2222-2222-222222222222',
    seats: generateSeats(40, 3000),
  },
];

// === Mock Bookings ===

const MOCK_BOOKINGS: Booking[] = [
  {
    id: 'eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee',
    user_id: '11111111-1111-1111-1111-111111111111',
    event_id: 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa',
    seats: [MOCK_EVENTS[0].seats[0], MOCK_EVENTS[0].seats[1]],
    status: 'pending',
    total_price: 5000,
    expires_at: new Date(now.getTime() + 5 * 60 * 1000).toISOString(),
    discount_percent: 0,
    created_at: now.toISOString(),
  },
  {
    id: 'ffffffff-ffff-ffff-ffff-ffffffffffff',
    user_id: '11111111-1111-1111-1111-111111111111',
    event_id: 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb',
    seats: [MOCK_EVENTS[1].seats[0]],
    status: 'paid',
    total_price: 5000,
    expires_at: new Date(now.getTime() - 10 * 60 * 1000).toISOString(),
    discount_percent: 10,
    promo_code: 'WINTER10',
    created_at: new Date(now.getTime() - 2 * 60 * 60 * 1000).toISOString(),
  },
];

// === Mock Tickets ===

function generateTickets(bookings: Booking[]): Ticket[] {
  const tickets: Ticket[] = [];
  bookings.forEach((b) => {
    b.seats.forEach((seat) => {
      tickets.push({
        id: `ticket-${b.id}-${seat.id}`,
        seat_id: seat.id,
        seat_row: seat.row,
        seat_number: seat.number,
        status: b.status === 'paid' ? 'valid' : b.status === 'refunded' ? 'refunded' : 'valid',
        booking_id: b.id,
      });
    });
  });
  return tickets;
}

const MOCK_TICKETS = generateTickets(MOCK_BOOKINGS);

// === Mock Organizer Stats ===

const MOCK_STATS: OrganizerStats[] = MOCK_EVENTS
  .filter((e) => e.owner_id === '22222222-2222-2222-2222-222222222222')
  .map((event) => {
    const sold = Math.floor(Math.random() * event.capacity * 0.7);
    return {
      event_id: event.id,
      event_title: event.title,
      total_tickets: event.capacity,
      sold_tickets: sold,
      revenue: sold * 2500,
      capacity: event.capacity,
      fill_rate: Math.round((sold / event.capacity) * 100),
    };
  });

// === Simulated delay ===

function delay(ms = 300): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// === Export ===

export { USERS, MOCK_EVENTS, MOCK_BOOKINGS, MOCK_TICKETS, MOCK_STATS, delay };

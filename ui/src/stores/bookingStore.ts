import { create } from 'zustand';
import type { Booking, Ticket } from '../types';
import {
  createBooking as fetchCreateBooking,
  payBooking as fetchPayBooking,
  cancelBooking as fetchCancelBooking,
  refundBooking as fetchRefundBooking,
  applyPromo as fetchApplyPromo,
  getTicketsByBooking,
  listBookings,
  isMock,
} from '../api/service';

type State = {
  bookings: Booking[];
  selectedBooking: Booking | null;
  tickets: Ticket[];
  loading: boolean;
  error: string | null;
};

type Actions = {
  loadMyBookings: () => Promise<void>;
  selectBooking: (bookingId: string) => void;
  createBooking: (eventId: string, seatIds: string[]) => Promise<Booking>;
  payBooking: (bookingId: string) => Promise<Booking>;
  cancelBooking: (bookingId: string) => Promise<Booking>;
  refundBooking: (bookingId: string) => Promise<Booking>;
  applyPromo: (bookingId: string, code: string) => Promise<Booking>;
  loadTickets: (bookingId: string) => void;
  refreshBookings: () => Promise<void>;
};

function upsertBooking(bookings: Booking[], booking: Booking): Booking[] {
  return bookings.some((item) => item.id === booking.id)
    ? bookings.map((item) => item.id === booking.id ? booking : item)
    : [booking, ...bookings];
}

export const useBookingStore = create<State & Actions>((set, get) => ({
  bookings: [],
  selectedBooking: null,
  tickets: [],
  loading: false,
  error: null,

  loadMyBookings: async () => {
    if (get().loading) return;
    set({ loading: true, error: null });
    try {
      set({ bookings: await listBookings(), loading: false });
    } catch (err) {
      set({ error: err instanceof Error ? err.message : 'Ошибка загрузки заказов', loading: false });
    }
  },

  selectBooking: (bookingId: string) => {
    const { bookings } = get();
    const booking = bookings.find((b) => b.id === bookingId) || null;
    set({ selectedBooking: booking });
    if (booking) {
      set({ tickets: getTicketsByBooking(bookingId) });
    }
  },

  createBooking: async (eventId: string, seatIds: string[]) => {
    set({ loading: true, error: null });
    try {
      const booking = await fetchCreateBooking({ event_id: eventId, seat_ids: seatIds });
      set({ bookings: upsertBooking(get().bookings, booking), loading: false });
      return booking;
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка создания брони', loading: false });
      throw err;
    }
  },

  payBooking: async (bookingId: string) => {
    set({ loading: true, error: null });
    try {
      const booking = await fetchPayBooking(bookingId);
      if (!isMock() && !booking.checkout_url) throw new Error('Ссылка на оплату недоступна. Проверьте конфигурацию шлюза.');
      if (booking.checkout_url) window.location.assign(booking.checkout_url);
      set({ bookings: upsertBooking(get().bookings, booking), loading: false });
      return booking;
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка оплаты', loading: false });
      throw err;
    }
  },

  cancelBooking: async (bookingId: string) => {
    set({ loading: true, error: null });
    try {
      const booking = await fetchCancelBooking(bookingId);
      set({ bookings: upsertBooking(get().bookings, booking), loading: false });
      return booking;
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка отмены', loading: false });
      throw err;
    }
  },

  refundBooking: async (bookingId: string) => {
    set({ loading: true, error: null });
    try {
      const booking = await fetchRefundBooking(bookingId);
      set({ bookings: upsertBooking(get().bookings, booking), loading: false });
      return booking;
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка возврата', loading: false });
      throw err;
    }
  },

  applyPromo: async (bookingId: string, code: string) => {
    set({ loading: true, error: null });
    try {
      const booking = await fetchApplyPromo(bookingId, { promo_code: code });
      set({ bookings: upsertBooking(get().bookings, booking), loading: false });
      return booking;
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка промокода', loading: false });
      throw err;
    }
  },

  loadTickets: (bookingId: string) => {
    set({ tickets: getTicketsByBooking(bookingId) });
  },

  refreshBookings: async () => {
    await get().loadMyBookings();
  },
}));

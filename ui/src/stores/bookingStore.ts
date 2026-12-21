import { create } from 'zustand';
import type { Booking, Ticket } from '../types';
import {
  createBooking as fetchCreateBooking,
  payBooking as fetchPayBooking,
  cancelBooking as fetchCancelBooking,
  refundBooking as fetchRefundBooking,
  applyPromo as fetchApplyPromo,
  getTicketsByBooking,
} from '../api/service';
import { useAuthStore } from './authStore';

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

export const useBookingStore = create<State & Actions>((set, get) => ({
  bookings: [],
  selectedBooking: null,
  tickets: [],
  loading: false,
  error: null,

  loadMyBookings: async () => {
    set({ loading: true, error: null });
    // In mock, we filter by current user
    const { MOCK_BOOKINGS } = await import('../data/mockData');
    const userId = useAuthStore.getState().user?.id || '';
    const myBookings = MOCK_BOOKINGS.filter((b) => b.user_id === userId);
    set({ bookings: myBookings, loading: false });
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
      // Refresh bookings
      const { MOCK_BOOKINGS } = await import('../data/mockData');
      const userId = useAuthStore.getState().user?.id || '';
      set({ bookings: MOCK_BOOKINGS.filter((b) => b.user_id === userId), loading: false });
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
      const { MOCK_BOOKINGS } = await import('../data/mockData');
      const userId = useAuthStore.getState().user?.id || '';
      set({ bookings: MOCK_BOOKINGS.filter((b) => b.user_id === userId), loading: false });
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
      const { MOCK_BOOKINGS } = await import('../data/mockData');
      const userId = useAuthStore.getState().user?.id || '';
      set({ bookings: MOCK_BOOKINGS.filter((b) => b.user_id === userId), loading: false });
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
      const { MOCK_BOOKINGS } = await import('../data/mockData');
      const userId = useAuthStore.getState().user?.id || '';
      set({ bookings: MOCK_BOOKINGS.filter((b) => b.user_id === userId), loading: false });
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
      const { MOCK_BOOKINGS } = await import('../data/mockData');
      const userId = useAuthStore.getState().user?.id || '';
      set({ bookings: MOCK_BOOKINGS.filter((b) => b.user_id === userId), loading: false });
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

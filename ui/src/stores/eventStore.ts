import { create } from 'zustand';
import type { Event, EventAfishaItem, AfishaResponse } from '../types';
import { getAfisha as fetchAfisha, getEvent as fetchEvent } from '../api/service';

type State = {
  events: EventAfishaItem[];
  total: number;
  limit: number;
  offset: number;
  selectedEvent: Event | null;
  loading: boolean;
  error: string | null;
};

type Actions = {
  loadAfisha: (limit?: number, offset?: number) => Promise<void>;
  loadEvent: (eventId: string) => Promise<void>;
  setSelectedEvent: (event: Event | null) => void;
  refreshAfisha: () => Promise<void>;
};

export const useEventStore = create<State & Actions>((set, get) => ({
  events: [],
  total: 0,
  limit: 20,
  offset: 0,
  selectedEvent: null,
  loading: false,
  error: null,

  loadAfisha: async (limit = 20, offset = 0) => {
    set({ loading: true, error: null });
    try {
      const data = await fetchAfisha(limit, offset);
      set({ events: data.events, total: data.total, limit: data.limit, offset: data.offset, loading: false });
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка загрузки афиши', loading: false });
    }
  },

  loadEvent: async (eventId: string) => {
    set({ loading: true, error: null });
    try {
      const event = await fetchEvent(eventId);
      set({ selectedEvent: event, loading: false });
    } catch (err: unknown) {
      set({ error: err instanceof Error ? err.message : 'Ошибка загрузки мероприятия', loading: false });
    }
  },

  setSelectedEvent: (event: Event | null) => {
    set({ selectedEvent: event });
  },

  refreshAfisha: async () => {
    const { limit, offset } = get();
    await get().loadAfisha(limit, offset);
  },
}));

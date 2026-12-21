import { create } from 'zustand';
import type { User } from '../types';
import { getUsers } from '../api/service';

type State = {
  user: User | null;
};

type Actions = {
  login: (userId: string) => void;
  logout: () => void;
};

export const useAuthStore = create<State & Actions>((set) => ({
  user: getUsers().find((user) => user.id === localStorage.getItem('userId')) ?? null,

  login: (userId: string) => {
    const users = getUsers();
    const user = users.find((u) => u.id === userId);
    if (!user) return;
    localStorage.setItem('userId', userId);
    set({ user });
  },

  logout: () => {
    localStorage.removeItem('userId');
    set({ user: null });
  },
}));

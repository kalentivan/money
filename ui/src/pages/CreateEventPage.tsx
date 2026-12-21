import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import Page from '../components/Page';
import { useAuthStore } from '../stores/authStore';
import { createEvent as createEventAPI, isMock } from '../api/service';

export default function CreateEventPage() {
  const navigate = useNavigate();
  const { user } = useAuthStore();
  const [form, setForm] = useState({
    title: '',
    description: '',
    start_time: '',
    duration_sec: 7200,
    capacity: 50,
    base_price: 2500,
  });
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!user || user.role !== 'owner') {
      setError('Только организатор может создавать мероприятия');
      return;
    }
    const startTime = new Date(form.start_time);
    if (Number.isNaN(startTime.getTime())) {
      setError('Укажите дату и время начала');
      return;
    }
    setLoading(true);
    setError('');
    try {
      await createEventAPI({ ...form, start_time: startTime.toISOString() });
      navigate(isMock() ? '/organizer' : '/');
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Ошибка создания');
    } finally {
      setLoading(false);
    }
  };

  return (
    <Page title="Создать мероприятие">
      <div className="card max-w-2xl">
        {error && (
          <div className="bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg mb-4">{error}</div>
        )}
        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="block text-sm font-medium text-gray-700 mb-1">Название</label>
            <input
              type="text"
              required
              value={form.title}
              onChange={(e) => setForm({ ...form, title: e.target.value })}
              className="input"
              placeholder="Ночь электронной музыки"
            />
          </div>
          <div>
            <label className="block text-sm font-medium text-gray-700 mb-1">Описание</label>
            <textarea
              required
              value={form.description}
              onChange={(e) => setForm({ ...form, description: e.target.value })}
              className="input"
              rows={3}
              placeholder="Фестиваль в парке с лучшими DJ города"
            />
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="block text-sm font-medium text-gray-700 mb-1">Дата и время</label>
              <input
                type="datetime-local"
                required
                value={form.start_time}
                onChange={(e) => setForm({ ...form, start_time: e.target.value })}
                className="input"
              />
            </div>
            <div>
              <label className="block text-sm font-medium text-gray-700 mb-1">Длительность (сек)</label>
              <input
                type="number"
                required
                min={1}
                value={form.duration_sec}
                onChange={(e) => setForm({ ...form, duration_sec: Number(e.target.value) })}
                className="input"
              />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="block text-sm font-medium text-gray-700 mb-1">Вместимость</label>
              <input
                type="number"
                required
                min={1}
                max={100}
                value={form.capacity}
                onChange={(e) => setForm({ ...form, capacity: Number(e.target.value) })}
                className="input"
              />
            </div>
            <div>
              <label className="block text-sm font-medium text-gray-700 mb-1">Цена билета (₽)</label>
              <input
                type="number"
                required
                min={1}
                value={form.base_price}
                onChange={(e) => setForm({ ...form, base_price: Number(e.target.value) })}
                className="input"
              />
            </div>
          </div>
          <div className="flex gap-3 pt-4">
            <button type="submit" disabled={loading} className="btn-primary">
              {loading ? 'Создание...' : 'Создать мероприятие'}
            </button>
            <button type="button" onClick={() => navigate('/organizer')} className="btn-secondary">
              Отмена
            </button>
          </div>
        </form>
      </div>
    </Page>
  );
}

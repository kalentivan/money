import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import Page from '../components/Page';
import { useAuthStore } from '../stores/authStore';

export default function OrganizerPage() {
  const { user } = useAuthStore();
  const [stats, setStats] = useState<any[]>([]);
  const [events, setEvents] = useState<any[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    loadOrganizerData();
  }, []);

  const loadOrganizerData = async () => {
    setLoading(true);
    try {
      // Load mock data
      const { MOCK_EVENTS, MOCK_BOOKINGS } = await import('../data/mockData');
      const myEvents = MOCK_EVENTS.filter((e) => e.owner_id === user?.id);

      const statsData = myEvents.map((event) => {
        const eventBookings = MOCK_BOOKINGS.filter(
          (b) => b.event_id === event.id && (b.status === 'paid' || b.status === 'refunded')
        );
        const soldTickets = eventBookings.reduce((sum, b) => sum + b.seats.length, 0);
        const revenue = eventBookings.reduce((sum, b) => sum + b.total_price, 0);
        return {
          event_id: event.id,
          event_title: event.title,
          total_tickets: event.capacity,
          sold_tickets: soldTickets,
          revenue,
          capacity: event.capacity,
          fill_rate: Math.round((soldTickets / event.capacity) * 100),
        };
      });

      setStats(statsData);
      setEvents(myEvents);
    } catch {
      // Error handling
    } finally {
      setLoading(false);
    }
  };

  const exportCSV = () => {
    const headers = ['Мероприятие', 'Продано билетов', 'Выручка (₽)', 'Вместимость', 'Заполняемость'];
    const rows = stats.map((s) => [
      s.event_title,
      s.sold_tickets,
      s.revenue,
      s.capacity,
      `${s.fill_rate}%`,
    ]);
    const csv = [headers, ...rows].map((r) => r.join(',')).join('\n');
    const blob = new Blob(['\ufeff' + csv], { type: 'text/csv;charset=utf-8;' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'sales_report.csv';
    a.click();
    URL.revokeObjectURL(url);
  };

  if (loading) {
    return (
      <Page title="Панель организатора">
        <div className="flex items-center justify-center py-20">
          <div className="text-gray-500">Загрузка...</div>
        </div>
      </Page>
    );
  }

  return (
    <Page
      title="Панель организатора"
      subtitle={user?.name || ''}
      action={
        <div className="flex flex-wrap gap-2">
          <Link to="/organizer/create" className="btn-primary text-sm">Создать мероприятие</Link>
          <button onClick={exportCSV} className="btn-secondary text-sm">
            📥 Экспорт CSV
          </button>
        </div>
      }
    >
      {/* Summary */}
      <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
        <div className="card">
          <div className="text-sm text-gray-500 mb-1">Мероприятий</div>
          <div className="text-3xl font-bold text-gray-900">{events.length}</div>
        </div>
        <div className="card">
          <div className="text-sm text-gray-500 mb-1">Всего продано билетов</div>
          <div className="text-3xl font-bold text-gray-900">{stats.reduce((s, st) => s + st.sold_tickets, 0)}</div>
        </div>
        <div className="card">
          <div className="text-sm text-gray-500 mb-1">Общая выручка</div>
          <div className="text-3xl font-bold text-gray-900">{stats.reduce((s, st) => s + st.revenue, 0).toLocaleString('ru-RU')} ₽</div>
        </div>
      </div>

      {/* Stats table */}
      <div className="card overflow-x-auto">
        <h3 className="text-lg font-semibold text-gray-900 mb-4">Продажи по мероприятиям</h3>
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-gray-200">
              <th className="text-left py-2 px-3 text-gray-600 font-medium">Мероприятие</th>
              <th className="text-right py-2 px-3 text-gray-600 font-medium">Продано</th>
              <th className="text-right py-2 px-3 text-gray-600 font-medium">Вместимость</th>
              <th className="text-right py-2 px-3 text-gray-600 font-medium">Заполняемость</th>
              <th className="text-right py-2 px-3 text-gray-600 font-medium">Выручка</th>
            </tr>
          </thead>
          <tbody>
            {stats.map((s) => (
              <tr key={s.event_id} className="border-b border-gray-100 hover:bg-gray-50">
                <td className="py-2 px-3 font-medium text-gray-900">{s.event_title}</td>
                <td className="py-2 px-3 text-right">{s.sold_tickets}</td>
                <td className="py-2 px-3 text-right">{s.capacity}</td>
                <td className="py-2 px-3 text-right">
                  <span className={`badge ${s.fill_rate >= 70 ? 'bg-green-100 text-green-800' : s.fill_rate >= 40 ? 'bg-yellow-100 text-yellow-800' : 'bg-gray-100 text-gray-800'}`}>
                    {s.fill_rate}%
                  </span>
                </td>
                <td className="py-2 px-3 text-right font-medium">{s.revenue.toLocaleString('ru-RU')} ₽</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Page>
  );
}

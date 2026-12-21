import { useEffect, useState } from 'react';
import Page from '../components/Page';
import { useAuthStore } from '../stores/authStore';

export default function ControllerPage() {
  const { user } = useAuthStore();
  const [events, setEvents] = useState<any[]>([]);
  const [selectedEventId, setSelectedEventId] = useState('');
  const [ticketCode, setTicketCode] = useState('');
  const [checkResult, setCheckResult] = useState<{ success: boolean; message: string; ticket?: any } | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    loadEvents();
  }, []);

  const loadEvents = async () => {
    setLoading(true);
    try {
      const { MOCK_EVENTS } = await import('../data/mockData');
      const planned = MOCK_EVENTS.filter((e) => e.status === 'planned');
      setEvents(planned);
      if (planned.length > 0) setSelectedEventId(planned[0].id);
    } catch {
      // Error
    } finally {
      setLoading(false);
    }
  };

  const handleCheck = async () => {
    if (!ticketCode.trim()) return;
    try {
      const { MOCK_TICKETS } = await import('../data/mockData');
      const ticket = MOCK_TICKETS.find((t) => t.id === ticketCode.trim());

      if (!ticket) {
        setCheckResult({ success: false, message: 'Билет не найден' });
        return;
      }

      if (ticket.status === 'used') {
        setCheckResult({ success: false, message: 'Билет уже использован' });
        return;
      }

      if (ticket.status === 'refunded') {
        setCheckResult({ success: false, message: 'Билет возвращён' });
        return;
      }

      // Mark as used
      ticket.status = 'used';
      setCheckResult({ success: true, message: 'Вход разрешён', ticket });
    } catch {
      setCheckResult({ success: false, message: 'Ошибка проверки' });
    }
  };

  if (loading) {
    return (
      <Page title="Контроль билетов">
        <div className="flex items-center justify-center py-20">
          <div className="text-gray-500">Загрузка...</div>
        </div>
      </Page>
    );
  }

  return (
    <Page title="Контроль билетов" subtitle={user?.name || ''}>
      {/* Assigned events */}
      <div className="card">
        <h3 className="text-lg font-semibold text-gray-900 mb-3">Назначенные мероприятия</h3>
        <div className="space-y-2">
          {events.map((e) => (
            <div key={e.id} className="flex items-center gap-3 p-3 bg-gray-50 rounded-lg">
              <input
                type="radio"
                name="event"
                checked={selectedEventId === e.id}
                onChange={() => setSelectedEventId(e.id)}
                className="text-primary-600"
              />
              <div>
                <div className="font-medium text-gray-900">{e.title}</div>
                <div className="text-sm text-gray-500">{new Date(e.start_time).toLocaleDateString('ru-RU')}</div>
              </div>
            </div>
          ))}
        </div>
      </div>

      {/* Check ticket */}
      <div className="card">
        <h3 className="text-lg font-semibold text-gray-900 mb-3">Проверить билет</h3>
        <div className="flex gap-2">
          <input
            type="text"
            value={ticketCode}
            onChange={(e) => { setTicketCode(e.target.value); setCheckResult(null); }}
            onKeyDown={(e) => e.key === 'Enter' && handleCheck()}
            placeholder="Введите ID билета (например: ticket-eeeeee...)"
            className="input flex-1"
          />
          <button onClick={handleCheck} className="btn-primary">
            Проверить
          </button>
        </div>

        {checkResult && (
          <div className={`mt-4 p-4 rounded-lg ${checkResult.success ? 'bg-green-50 border border-green-200' : 'bg-red-50 border border-red-200'}`}>
            <div className={`font-semibold ${checkResult.success ? 'text-green-800' : 'text-red-800'}`}>
              {checkResult.success ? '✅' : '❌'} {checkResult.message}
            </div>
            {checkResult.ticket && (
              <div className="text-sm text-gray-600 mt-2">
                Ряд: {checkResult.ticket.seat_row}, Место: {checkResult.ticket.seat_number}
              </div>
            )}
          </div>
        )}
      </div>
    </Page>
  );
}

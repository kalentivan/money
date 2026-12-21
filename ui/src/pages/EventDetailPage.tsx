import { useEffect, useState } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import { useEventStore } from '../stores/eventStore';
import { useAuthStore } from '../stores/authStore';
import Page from '../components/Page';
import SeatMap from '../components/SeatMap';
import BookingDrawer from '../components/BookingDrawer';

export default function EventDetailPage() {
  const { eventId } = useParams<{ eventId: string }>()!;
  const navigate = useNavigate();
  const { selectedEvent: event, loading, error, loadEvent } = useEventStore();
  const { user } = useAuthStore();
  const [selectedSeats, setSelectedSeats] = useState<string[]>([]);
  const [showBooking, setShowBooking] = useState(false);

  useEffect(() => { if (eventId) void loadEvent(eventId); }, [eventId, loadEvent, user]);

  if (loading && !event) {
    return (
      <Page title="Загрузка...">
        <div className="flex items-center justify-center py-20">
          <div className="text-gray-500">Загрузка мероприятия...</div>
        </div>
      </Page>
    );
  }

  if (error || !event) {
    return (
      <Page title="Мероприятие не найдено">
        <div className="bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg">
          {error || 'Мероприятие не найдено'}
        </div>
        <button onClick={() => navigate('/')} className="btn-secondary mt-4">
          ← Назад в афишу
        </button>
      </Page>
    );
  }

  const formatDate = (iso: string) => new Date(iso).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric' });
  const formatTime = (iso: string) => new Date(iso).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  const formatDuration = (sec: number) => {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (h > 0 && m > 0) return `${h} ч ${m} мин`;
    if (h > 0) return `${h} ч`;
    return `${m} мин`;
  };

  const handleSeatToggle = (seatId: string) => {
    setSelectedSeats((prev) =>
      prev.includes(seatId) ? prev.filter((id) => id !== seatId) : [...prev, seatId]
    );
  };

  const canBook = user?.role === 'client';
  const selectedTotal = event.seats
    .filter((seat) => selectedSeats.includes(seat.id))
    .reduce((sum, seat) => sum + seat.price, 0);

  return (
    <Page title={event.title}>
      <button onClick={() => navigate('/')} className="text-sm text-primary-600 hover:text-primary-700 mb-4">
        ← Назад в афишу
      </button>

      {/* Event info */}
      <div className="card">
        <div className="flex flex-col md:flex-row md:items-start justify-between gap-4">
          <div>
            <h2 className="text-xl font-bold text-gray-900 mb-2">{event.title}</h2>
            <p className="text-gray-600 mb-4">{event.description}</p>
            <div className="flex flex-wrap gap-4 text-sm text-gray-600">
              <span>📅 {formatDate(event.start_time)}</span>
              <span>🕐 {formatTime(event.start_time)}</span>
              <span>⏱ {formatDuration(event.duration_sec)}</span>
              <span>👥 {event.capacity} мест</span>
            </div>
          </div>
          <div className="text-right">
            <span className={`badge ${event.status === 'planned' ? 'bg-green-100 text-green-800' : event.status === 'cancelled' ? 'bg-red-100 text-red-800' : 'bg-gray-100 text-gray-800'}`}>
              {event.status === 'planned' ? 'Запланировано' : event.status === 'cancelled' ? 'Отменено' : 'Завершено'}
            </span>
          </div>
        </div>
      </div>

      {/* Seat map */}
      {event.status === 'planned' && (
        <div className="card">
          <h3 className="text-lg font-semibold text-gray-900 mb-4">Схема зала</h3>
          {!canBook && (
            <p className="text-sm text-gray-600 mb-4">Чтобы забронировать места, войдите как покупатель.</p>
          )}
          <SeatMap
            seats={event.seats}
            selectedSeats={selectedSeats}
            onToggle={handleSeatToggle}
          />
          {selectedSeats.length > 0 && (
            <div className="mt-4 pt-4 border-t border-gray-200">
              <div className="flex items-center justify-between">
                <div>
                  <span className="text-sm text-gray-600">
                    Выбрано мест: <strong>{selectedSeats.length}</strong>
                  </span>
                  <span className="ml-4 text-sm text-gray-600">
                    Итого: <strong className="text-lg text-gray-900">
                      {selectedTotal.toLocaleString('ru-RU')} ₽
                    </strong>
                  </span>
                </div>
                {canBook && (
                  <button onClick={() => setShowBooking(true)} className="btn-primary">
                    Забронировать
                  </button>
                )}
              </div>
            </div>
          )}
        </div>
      )}

      {/* Booking drawer */}
      {showBooking && canBook && (
        <BookingDrawer
          eventId={event.id}
          seatIds={selectedSeats}
          estimatedTotal={selectedTotal}
          onClose={() => { setShowBooking(false); setSelectedSeats([]); }}
        />
      )}
    </Page>
  );
}

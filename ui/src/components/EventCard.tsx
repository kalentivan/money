import { useNavigate } from 'react-router-dom';
import type { EventAfishaItem } from '../types';

interface EventCardProps {
  event: EventAfishaItem;
}

export default function EventCard({ event }: EventCardProps) {
  const navigate = useNavigate();

  const formatDate = (iso: string) => {
    const d = new Date(iso);
    return d.toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric' });
  };

  const formatTime = (iso: string) => {
    const d = new Date(iso);
    return d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  };

  const formatDuration = (sec: number) => {
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (h > 0 && m > 0) return `${h} ч ${m} мин`;
    if (h > 0) return `${h} ч`;
    return `${m} мин`;
  };

  return (
    <div className="card hover:shadow-md transition-shadow cursor-pointer" onClick={() => navigate(`/events/${event.id}`)}>
      <div className="flex justify-between items-start">
        <div className="flex-1">
          <h3 className="text-lg font-semibold text-gray-900 mb-1">{event.title}</h3>
          <p className="text-sm text-gray-500 mb-3 line-clamp-2">{event.description}</p>
          <div className="flex flex-wrap gap-4 text-sm text-gray-600">
            <span>📅 {formatDate(event.start_time)}</span>
            <span>🕐 {formatTime(event.start_time)}</span>
            <span>⏱ {formatDuration(event.duration_sec)}</span>
          </div>
        </div>
        <div className="text-right ml-4">
          <div className="text-lg font-bold text-gray-900">{event.min_price.toLocaleString('ru-RU')} ₽</div>
          <div className="text-xs text-gray-500">от</div>
        </div>
      </div>
      <div className="mt-4 flex items-center justify-between">
        <span className="badge bg-green-100 text-green-800">{event.available_seats} мест свободно</span>
        <span className="text-sm text-primary-600 font-medium hover:text-primary-700">Подробнее →</span>
      </div>
    </div>
  );
}

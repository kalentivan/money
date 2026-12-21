import { useEffect, useCallback } from 'react';
import { useEventStore } from '../stores/eventStore';
import EventCard from '../components/EventCard';
import Pagination from '../components/Pagination';
import Page from '../components/Page';

export default function AfishaPage() {
  const { events, total, limit, offset, loading, error, loadAfisha, refreshAfisha } = useEventStore();

  const load = useCallback((l = limit, o = offset) => loadAfisha(l, o), [loadAfisha, limit, offset]);

  useEffect(() => { load(); }, [load]);

  if (loading && events.length === 0) {
    return (
      <Page title="Афиша мероприятий">
        <div className="flex items-center justify-center py-20">
          <div className="text-gray-500">Загрузка афиши...</div>
        </div>
      </Page>
    );
  }

  return (
    <Page title="Афиша мероприятий" action={
      <button onClick={() => load(limit, 0)} className="btn-secondary text-sm">
        Обновить
      </button>
    }>
      {error && (
        <div className="bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg">
          {error}
        </div>
      )}

      {events.length === 0 ? (
        <div className="text-center py-20">
          <div className="text-4xl mb-4">🎭</div>
          <p className="text-gray-500 text-lg">Мероприятий пока нет</p>
        </div>
      ) : (
        <>
          <div className="grid gap-4 md:grid-cols-2">
            {events.map((event) => (
              <EventCard key={event.id} event={event} />
            ))}
          </div>
          <Pagination total={total} limit={limit} offset={offset} onPageChange={load} />
        </>
      )}
    </Page>
  );
}

import { useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import { useBookingStore } from '../stores/bookingStore';
import { useAuthStore } from '../stores/authStore';
import Page from '../components/Page';

export default function MyBookingsPage() {
  const navigate = useNavigate();
  const { user } = useAuthStore();
  const { bookings, loading, error, loadMyBookings, payBooking, cancelBooking, refundBooking } = useBookingStore();

  useEffect(() => {
    if (!user) { navigate('/'); return; }
    loadMyBookings();
  }, [user, loadMyBookings, navigate]);

  const hasPending = bookings.some((booking) => booking.status === 'pending' && new Date(booking.expires_at).getTime() > Date.now());
  useEffect(() => {
    if (!user || !hasPending) return;
    const timer = window.setInterval(loadMyBookings, 3000);
    return () => window.clearInterval(timer);
  }, [user, hasPending, loadMyBookings]);

  if (loading && bookings.length === 0) {
    return (
      <Page title="Мои заказы">
        <div className="flex items-center justify-center py-20">
          <div className="text-gray-500">Загрузка...</div>
        </div>
      </Page>
    );
  }

  const handleCancel = async (id: string) => {
    if (!confirm('Отменить бронь?')) return;
    try { await cancelBooking(id); } catch { /* handled by store */ }
  };

  const handleRefund = async (id: string, simulated: boolean) => {
    const prompt = simulated
      ? 'Вернуть билет в тестовом режиме? Места освободятся, списание в шлюзе не изменится.'
      : 'Вернуть билет? Деньги будут возвращены после подтверждения.';
    if (!confirm(prompt)) return;
    try { await refundBooking(id); } catch { /* handled by store */ }
  };

  const formatDate = (iso: string) => new Date(iso).toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: 'numeric', hour: '2-digit', minute: '2-digit' });

  const statusLabels: Record<string, { label: string; cls: string }> = {
    pending: { label: 'Ожидает оплаты', cls: 'bg-yellow-100 text-yellow-800' },
    paid: { label: 'Оплачен', cls: 'bg-green-100 text-green-800' },
    cancelled: { label: 'Отменён', cls: 'bg-red-100 text-red-800' },
    failed: { label: 'Не оплачен', cls: 'bg-red-100 text-red-800' },
    refunded: { label: 'Возвращён', cls: 'bg-blue-100 text-blue-800' },
  };

  const getEventTitle = (eventId: string) => {
    // Simplified: just show event_id short
    return eventId.substring(0, 8) + '...';
  };

  return (
    <Page title="Мои заказы" subtitle={user?.name || ''}>
      {error && (
        <div className="bg-red-50 border border-red-200 text-red-700 px-4 py-3 rounded-lg">{error}</div>
      )}

      {bookings.length === 0 ? (
        <div className="text-center py-20">
          <div className="text-4xl mb-4">🎫</div>
          <p className="text-gray-500 text-lg">У вас пока нет заказов</p>
          <button onClick={() => navigate('/')} className="btn-primary mt-4">
            Перейти в афишу
          </button>
        </div>
      ) : (
        <div className="space-y-4">
          {bookings.map((b) => {
            const st = statusLabels[b.status] || { label: b.status, cls: 'bg-gray-100 text-gray-800' };
            return (
              <div key={b.id} className="card">
                <div className="flex items-start justify-between">
                  <div className="flex-1">
                    <div className="flex items-center gap-2 mb-2">
                      <span className="font-semibold text-gray-900">Заказ #{b.id.substring(0, 8)}</span>
                      <span className={`badge ${st.cls}`}>{st.label}</span>
                    </div>
                    <div className="text-sm text-gray-600 mb-1">
                      Мероприятие: <strong>{getEventTitle(b.event_id)}</strong>
                    </div>
                    <div className="text-sm text-gray-600 mb-1">
                      Места: {b.seats.map((s) => `${s.row}${s.number}`).join(', ')}
                    </div>
                    <div className="text-sm text-gray-600">
                      Создан: {formatDate(b.created_at)}
                      {b.expires_at && b.status === 'pending' && <span> · Истекает: {formatDate(b.expires_at)}</span>}
                    </div>
                    {b.promo_code && (
                      <div className="text-sm text-green-600 mt-1">
                        Промокод: {b.promo_code} (скидка {b.discount_percent}%)
                      </div>
                    )}
                  </div>
                  <div className="text-right ml-6">
                    <div className="text-xl font-bold text-gray-900">{b.total_price.toLocaleString('ru-RU')} ₽</div>
                  </div>
                </div>

                {/* Actions */}
                {b.status === 'pending' && (
                  <div className="mt-4 pt-4 border-t border-gray-200 flex gap-2">
                    <button onClick={() => { void payBooking(b.id).catch(() => undefined); }} disabled={loading || new Date(b.expires_at).getTime() <= Date.now()} className="btn-primary text-sm">
                      Оплатить
                    </button>
                    <button onClick={() => handleCancel(b.id)} className="btn-secondary text-sm">
                      Отменить
                    </button>
                  </div>
                )}
                {b.status === 'refunded' && b.refund_simulated && (
                  <p className="mt-4 text-sm text-gray-600">Тестовый возврат. Сумма в AcquireMock не менялась.</p>
                )}
                {b.status === 'paid' && (
                  <div className="mt-4 pt-4 border-t border-gray-200 flex gap-2">
                    <button onClick={() => handleRefund(b.id, b.refund_simulated === true)} disabled={loading} className="btn-danger text-sm">
                      Вернуть билет
                    </button>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </Page>
  );
}

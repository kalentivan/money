import { useState } from 'react';
import { useBookingStore } from '../stores/bookingStore';
import type { Booking } from '../types';

interface BookingDrawerProps {
  eventId: string;
  seatIds: string[];
  onClose: () => void;
}

export default function BookingDrawer({ eventId, seatIds, onClose }: BookingDrawerProps) {
  const { createBooking, applyPromo, payBooking, loading, error } = useBookingStore();
  const [step, setStep] = useState<'confirm' | 'promo' | 'paid'>('confirm');
  const [booking, setBooking] = useState<Booking | null>(null);
  const [promoCode, setPromoCode] = useState('');
  const [promoError, setPromoError] = useState('');

  const handleCreate = async () => {
    try {
      const b = await createBooking(eventId, seatIds);
      setBooking(b);
      setStep('promo');
    } catch {
      // Error is in store
    }
  };

  const handlePromo = async () => {
    if (!booking) return;
    setPromoError('');
    try {
      const b = await applyPromo(booking.id, promoCode);
      setBooking(b);
    } catch (err: unknown) {
      setPromoError(err instanceof Error ? err.message : 'Ошибка промокода');
    }
  };

  const handlePay = async () => {
    if (!booking) return;
    try {
      const b = await payBooking(booking.id);
      setBooking(b);
      if (b.status !== 'paid') return;
      setStep('paid');
      setTimeout(onClose, 2000);
    } catch {
      // Error in store
    }
  };

  const totalPrice = booking?.total_price ?? 0;
  const discount = booking?.discount_percent ?? 0;
  const originalPrice = discount > 0 ? Math.round(totalPrice / (100 - discount) * 100) : totalPrice;

  return (
    <div className="fixed inset-0 bg-black/50 z-50 flex items-center justify-center p-4">
      <div className="bg-white rounded-2xl shadow-xl max-w-md w-full p-6">
        {/* Header */}
        <div className="flex items-center justify-between mb-4">
          <h3 className="text-lg font-bold text-gray-900">
            {step === 'confirm' && 'Подтверждение бронирования'}
            {step === 'promo' && 'Бронирование'}
            {step === 'paid' && 'Оплата'}
          </h3>
          <button onClick={onClose} className="text-gray-400 hover:text-gray-600 text-xl">&times;</button>
        </div>

        {error && step !== 'paid' && (
          <div className="bg-red-50 border border-red-200 text-red-700 px-4 py-2 rounded-lg mb-4 text-sm">
            {error}
          </div>
        )}

        {step === 'confirm' && (
          <div className="space-y-4">
            <div className="text-sm text-gray-600">
              Выбрано мест: <strong>{seatIds.length}</strong>
            </div>
            <div className="bg-gray-50 rounded-lg p-4">
              <div className="text-sm text-gray-500">Итого к оплате:</div>
              <div className="text-2xl font-bold text-gray-900">
                {(() => {
                  // Calculate from mock data
                  return '...';
                })()}
                {seatIds.length} × 2 500 ₽ = 5 000 ₽
              </div>
            </div>
            <div className="text-xs text-gray-500">
              Холд действует 10 минут. Оплатите вовремя.
            </div>
            <div className="flex gap-3">
              <button onClick={handleCreate} disabled={loading} className="btn-primary flex-1">
                {loading ? 'Создание...' : 'Забронировать'}
              </button>
              <button onClick={onClose} className="btn-secondary">
                Отмена
              </button>
            </div>
          </div>
        )}

        {step === 'promo' && booking && (
          <div className="space-y-4">
            <div className="bg-gray-50 rounded-lg p-4">
              <div className="flex justify-between text-sm mb-2">
                <span className="text-gray-600">Сумма:</span>
                <span className="font-medium">{originalPrice.toLocaleString('ru-RU')} ₽</span>
              </div>
              {discount > 0 ? (
                <>
                  <div className="flex justify-between text-sm mb-2 text-green-600">
                    <span>Промокод {booking.promo_code} ({discount}%):</span>
                    <span>-{discount}%</span>
                  </div>
                  <div className="flex justify-between text-sm border-t border-gray-200 pt-2">
                    <span className="font-medium">Итого:</span>
                    <span className="font-bold text-lg">{totalPrice.toLocaleString('ru-RU')} ₽</span>
                  </div>
                </>
              ) : (
                <div className="flex justify-between text-sm border-t border-gray-200 pt-2">
                  <span className="font-medium">Итого:</span>
                  <span className="font-bold text-lg">{totalPrice.toLocaleString('ru-RU')} ₽</span>
                </div>
              )}
            </div>

            <div>
              <label className="block text-sm font-medium text-gray-700 mb-1">Промокод (необязательно)</label>
              <div className="flex gap-2">
                <input
                  type="text"
                  value={promoCode}
                  onChange={(e) => setPromoCode(e.target.value)}
                  placeholder="SUMMER10"
                  className="input flex-1"
                />
                <button onClick={handlePromo} disabled={loading} className="btn-secondary">
                  Применить
                </button>
              </div>
              {promoError && <div className="text-red-600 text-sm mt-1">{promoError}</div>}
            </div>

            <div className="flex gap-3">
              <button onClick={handlePay} disabled={loading} className="btn-primary flex-1">
                {loading ? 'Оплата...' : 'Оплатить'}
              </button>
              <button onClick={() => setStep('confirm')} className="btn-secondary">
                Назад
              </button>
            </div>
          </div>
        )}

        {step === 'paid' && (
          <div className="text-center py-6">
            <div className="text-5xl mb-4">✅</div>
            <h4 className="text-lg font-bold text-gray-900 mb-2">Оплата прошла!</h4>
            <p className="text-gray-500 text-sm">Билеты будут доступны в вашем личном кабинете</p>
          </div>
        )}
      </div>
    </div>
  );
}

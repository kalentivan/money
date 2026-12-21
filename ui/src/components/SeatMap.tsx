import type { Seat } from '../types';

interface SeatMapProps {
  seats: Seat[];
  selectedSeats: string[];
  onToggle: (seatId: string) => void;
}

export default function SeatMap({ seats, selectedSeats, onToggle }: SeatMapProps) {
  // Group seats by row
  const rows = new Map<string, Seat[]>();
  seats.forEach((s) => {
    const rowSeats = rows.get(s.row) || [];
    rowSeats.push(s);
    rows.set(s.row, rowSeats);
  });

  const rowLabels = Array.from(rows.keys()).sort();

  const seatColor = (status: string, isSelected: boolean) => {
    if (isSelected) return 'bg-primary-600 text-white border-primary-700 cursor-pointer hover:bg-primary-700';
    switch (status) {
      case 'free': return 'bg-green-100 text-green-800 border-green-300 cursor-pointer hover:bg-green-200';
      case 'booked': return 'bg-yellow-100 text-yellow-800 border-yellow-300 cursor-not-allowed opacity-60';
      case 'occupy': return 'bg-red-100 text-red-800 border-red-300 cursor-not-allowed opacity-60';
      default: return 'bg-gray-100 text-gray-800 border-gray-300';
    }
  };

  return (
    <div>
      {/* Legend */}
      <div className="flex flex-wrap gap-4 mb-4 text-sm">
        <div className="flex items-center gap-2">
          <div className="w-4 h-4 rounded bg-green-100 border border-green-300"></div>
          <span className="text-gray-600">Свободно</span>
        </div>
        <div className="flex items-center gap-2">
          <div className="w-4 h-4 rounded bg-yellow-100 border border-yellow-300"></div>
          <span className="text-gray-600">Забронировано</span>
        </div>
        <div className="flex items-center gap-2">
          <div className="w-4 h-4 rounded bg-red-100 border border-red-300"></div>
          <span className="text-gray-600">Занято</span>
        </div>
        <div className="flex items-center gap-2">
          <div className="w-4 h-4 rounded bg-primary-600"></div>
          <span className="text-gray-600">Выбрано</span>
        </div>
      </div>

      {/* Stage */}
      <div className="text-center mb-4">
        <div className="inline-block px-8 py-2 bg-gray-200 text-gray-600 text-sm font-medium rounded-b-lg">
          СЦЕНА
        </div>
      </div>

      {/* Rows */}
      <div className="space-y-2">
        {rowLabels.map((rowLabel) => {
          const rowSeats = rows.get(rowLabel)!;
          return (
            <div key={rowLabel} className="flex items-center gap-2">
              <div className="w-6 text-right text-sm font-medium text-gray-500">{rowLabel}</div>
              <div className="flex gap-1.5 flex-wrap">
                {rowSeats.map((seat) => (
                  <button
                    key={seat.id}
                    onClick={() => seat.status === 'free' && onToggle(seat.id)}
                    disabled={seat.status !== 'free'}
                    className={`w-9 h-9 rounded-lg text-xs font-medium border transition-colors ${seatColor(seat.status, selectedSeats.includes(seat.id))}`}
                    title={`Ряд ${seat.row}, Место ${seat.number} — ${seat.price} ₽`}
                  >
                    {seat.number}
                  </button>
                ))}
              </div>
              <div className="w-6 text-sm text-gray-500">{rowLabel}</div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

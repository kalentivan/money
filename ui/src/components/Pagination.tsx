import { useEffect, useState } from 'react';

interface PaginationProps {
  total: number;
  limit: number;
  offset: number;
  onPageChange: (limit: number, offset: number) => void;
}

export default function Pagination({ total, limit, offset, onPageChange }: PaginationProps) {
  const totalPages = Math.ceil(total / limit);
  const currentPage = Math.floor(offset / limit);
  const [pages, setPages] = useState<number[]>([]);

  useEffect(() => {
    const start = Math.max(0, currentPage - 2);
    const end = Math.min(totalPages, start + 5);
    const p = Array.from({ length: end - start }, (_, i) => start + i);
    setPages(p);
  }, [currentPage, totalPages]);

  if (totalPages <= 1) return null;

  return (
    <div className="flex items-center justify-center gap-2">
      <button
        onClick={() => onPageChange(limit, Math.max(0, offset - limit))}
        disabled={offset === 0}
        className="btn-secondary text-sm disabled:opacity-40"
      >
        ← Назад
      </button>
      {pages.map((p) => (
        <button
          key={p}
          onClick={() => onPageChange(limit, p * limit)}
          className={`w-10 h-10 rounded-lg text-sm font-medium transition-colors ${
            p === currentPage ? 'bg-primary-600 text-white' : 'bg-white text-gray-700 hover:bg-gray-100 border border-gray-200'
          }`}
        >
          {p + 1}
        </button>
      ))}
      <button
        onClick={() => onPageChange(limit, Math.min(totalPages - 1, currentPage + 1) * limit)}
        disabled={offset + limit >= total}
        className="btn-secondary text-sm disabled:opacity-40"
      >
        Вперёд →
      </button>
    </div>
  );
}

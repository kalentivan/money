import type { ReactNode } from 'react';

interface PageProps {
  title: string;
  children: ReactNode;
  subtitle?: string;
  action?: ReactNode;
}

export default function Page({ title, children, subtitle, action }: PageProps) {
  return (
    <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8 py-8">
      <div className="flex items-center justify-between mb-6">
        <div>
          <h1 className="text-2xl font-bold text-gray-900">{title}</h1>
          {subtitle && <p className="text-gray-500 mt-1">{subtitle}</p>}
        </div>
        {action && <div>{action}</div>}
      </div>
      <div className="space-y-6">{children}</div>
    </div>
  );
}

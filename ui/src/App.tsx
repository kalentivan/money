import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom';
import Header from './components/Header';
import ScrollToTop from './components/ScrollToTop';
import AfishaPage from './pages/AfishaPage';
import EventDetailPage from './pages/EventDetailPage';
import MyBookingsPage from './pages/MyBookingsPage';
import OrganizerPage from './pages/OrganizerPage';
import ControllerPage from './pages/ControllerPage';
import CreateEventPage from './pages/CreateEventPage';
import { useAuthStore } from './stores/authStore';

export default function App() {
  return (
    <BrowserRouter>
      <ScrollToTop />
      <Header />
      <main>
        <Routes>
          <Route path="/" element={<AfishaPage />} />
          <Route path="/events/:eventId" element={<EventDetailPage />} />
          <Route path="/my-bookings" element={<ProtectedRoute component={<MyBookingsPage />} allowedRoles={['client']} />} />
          <Route path="/organizer" element={<ProtectedRoute component={<OrganizerPage />} allowedRoles={['owner']} />} />
          <Route path="/organizer/create" element={<ProtectedRoute component={<CreateEventPage />} allowedRoles={['owner']} />} />
          <Route path="/controller" element={<ProtectedRoute component={<ControllerPage />} allowedRoles={['controller']} />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </main>
    </BrowserRouter>
  );
}

function ProtectedRoute({ component, allowedRoles }: { component: React.ReactNode; allowedRoles: string[] }) {
  const { user } = useAuthStore();
  if (!user) return <Navigate to="/" replace />;
  if (!allowedRoles.includes(user.role)) {
    return (
      <div className="max-w-7xl mx-auto px-4 py-20 text-center">
        <div className="text-4xl mb-4">🔒</div>
        <h2 className="text-xl font-bold text-gray-900 mb-2">Доступ запрещён</h2>
        <p className="text-gray-500">У вас нет прав для доступа к этой странице</p>
      </div>
    );
  }
  return component;
}

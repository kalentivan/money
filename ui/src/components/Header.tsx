import { Link, useLocation, useNavigate } from 'react-router-dom';
import { useAuthStore } from '../stores/authStore';
import { getUsers } from '../api/service';

export default function Header() {
  const { user, logout } = useAuthStore();
  const location = useLocation();
  const navigate = useNavigate();

  const handleLogout = () => {
    logout();
    navigate('/');
  };

  const isActive = (path: string) => location.pathname === path;

  return (
    <header className="bg-white border-b border-gray-200 sticky top-0 z-50">
      <div className="max-w-7xl mx-auto px-4 sm:px-6 lg:px-8">
        <div className="flex items-center justify-between h-16">
          {/* Logo */}
          <Link to="/" className="flex items-center gap-2">
            <span className="text-2xl">🎫</span>
            <span className="text-xl font-bold text-gray-900">Ticketing</span>
          </Link>

          {/* Navigation */}
          {user ? (
            <nav className="hidden md:flex items-center gap-1">
              <NavLink to="/" active={isActive('/')} label="Афиша" />
              {user.role === 'client' && <NavLink to="/my-bookings" active={isActive('/my-bookings')} label="Мои заказы" />}
              {user.role === 'owner' && <NavLink to="/organizer" active={isActive('/organizer')} label="Организатор" />}
              {user.role === 'controller' && <NavLink to="/controller" active={isActive('/controller')} label="Контроль" />}
            </nav>
          ) : (
            <nav className="hidden md:flex items-center gap-1">
              <NavLink to="/" active={isActive('/')} label="Афиша" />
            </nav>
          )}

          {/* User */}
          <div className="flex items-center gap-3">
            {user ? (
              <div className="flex items-center gap-3">
                <div className="text-sm text-right">
                  <div className="font-medium text-gray-900">{user.name}</div>
                  <div className="text-xs text-gray-500">
                    {user.role === 'client' && 'Покупатель'}
                    {user.role === 'owner' && 'Организатор'}
                    {user.role === 'controller' && 'Контролёр'}
                  </div>
                </div>
                <button onClick={handleLogout} className="text-sm text-gray-500 hover:text-gray-700">
                  Выйти
                </button>
              </div>
            ) : (
              <SelectUser />
            )}
          </div>
        </div>
      </div>
    </header>
  );
}

function NavLink({ to, active, label }: { to: string; active: boolean; label: string }) {
  return (
    <Link
      to={to}
      className={`px-3 py-2 rounded-lg text-sm font-medium transition-colors ${
        active ? 'bg-primary-100 text-primary-700' : 'text-gray-600 hover:text-gray-900 hover:bg-gray-100'
      }`}
    >
      {label}
    </Link>
  );
}

function SelectUser() {
  const { login } = useAuthStore();

  return (
    <select
      onChange={(e) => {
        if (e.target.value) login(e.target.value);
      }}
      className="text-sm border border-gray-300 rounded-lg px-2 py-1.5 outline-none focus:ring-2 focus:ring-primary-500"
      defaultValue=""
    >
      <option value="" disabled>Войти как...</option>
      {getUsers().map((u) => (
        <option key={u.id} value={u.id}>
          {u.name} ({u.role === 'client' ? 'Покупатель' : u.role === 'owner' ? 'Организатор' : 'Контролёр'})
        </option>
      ))}
    </select>
  );
}

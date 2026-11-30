Основной сервис билетной платформы: HTTP API, бронирование мест в PostgreSQL и интеграция AcquireMock.

Для локального запуска всего стенда используйте команды из корневого README. Переменные подключения перечислены в `.env.example`.

Основные маршруты: `GET /api/events`, `POST /api/bookings`, `GET /api/bookings`, `POST /api/bookings/{id}/payment`, `POST /webhook`. Демо-вход `/auth/demo-login` включается только параметром `DEMO_AUTH_ENABLED=true`.

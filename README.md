# Money — билетная платформа

Основной Go backend использует PostgreSQL для мероприятий, бронирований и билетов. Оплата бронирования проходит через AcquireMock. Подписанный webhook подтверждает бронь, меняет места на занятые, выпускает билеты и записывает событие `booking.paid` в transactional outbox.

## Локальный запуск

```bash
cp .env.example .env
docker compose up --build
```

Откройте [http://localhost:8080](http://localhost:8080). Выберите демо-покупателя, места на мероприятии и нажмите «Оплатить». Платёжная страница AcquireMock доступна на порту 8000. Тестовая карта: `4444 4444 4444 4444`, срок `12/29`, CVV `123`, OTP `1234`.

Демо-вход использует покупателей из `migrations/db/0002_seed.sql` и включён только локальной конфигурацией Compose. Он не заменяет аутентификацию для production. Тестовый платёжный сервис не списывает реальные деньги. Значения по умолчанию в `.env.example` не предназначены для публичного развёртывания.

Пользовательские сценарии, API и поведение поздних webhook описаны в [INTEGRATION.md](INTEGRATION.md). Проектные материалы: [ТЗ](docs/description.md), [архитектура](docs/architecture/C4_v2.png), [Use Cases](docs/architecture/useCases.png).

## Проверки

```bash
cd main && go test -race ./... && go build ./...
```


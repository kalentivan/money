## Архитектура проекта
Коротко: это билетная платформа, бэкенд на Go.

[C4](docs/architecture/C4_v2.png)  
[Use Cases](docs/architecture/useCases.png)

Сервисы:
- main (основной сервис)
- payments (мок платёжного шлюза)
- notifications (консьюмер уведомлений)
- UI (web интерфейс, SPA)

### Main
##### Контейнеры
- БД (PostgreSQL)
- Приложение (бэкенд на Go 1.27.1)

##### Архитектура
Clean/Hexagonal: 
internal/core/domain (бизнес сущности), 
internal/core/application/usecases (конкретные пользовательские сценарии, имплементация с учётом выбранной инфраструктуры сервиса), 
internal/core/ports (интерфейсы адаптеров), 
internal/adapters (адаптеры - конкртеные имплементации, реализующие интерфейс)

##### HTTP API
- Входящий адаптер на `chi`, прикладные маршруты доступны под префиксом `/api/v1`; версия передаётся в URL, а не в заголовке.
- Идентификация только через заголовок `X-User-Id` (UUID). Проверка роли и доступа к конкретному объекту выполняется в usecases; HTTP-адаптер только мапит ошибки в HTTP-статусы.
- Swagger UI отдаётся сервером по `/api/v1/docs/index.html`, спецификация — по `/api/v1/docs/swagger.json`. Артефакты генерируются `make swagger-gen` и лежат в `main/internal/adapters/in/http/docs/`; общие архитектурные решения описываются в `docs/`.
- Входящие запросы инструментированы `otelhttp`: принимается `traceparent`, идентификатор трейса добавляется в Problem JSON ошибок, экспорт в OTLP настраивается через стандартные `OTEL_*`.
- Афиша доступна по `GET /api/v1/events?limit=&offset=` (краткий список мероприятий без схемы мест; `limit` 1..100, default 20; в ответе есть `total/limit/offset`). Требуется `X-User-Id` любой роли.
- `/healthz` и `/readyz` не требуют `X-User-Id`; readiness проверяет соединение с PostgreSQL.

### Payments

- `main` проверяет владельца брони и сохраняет запрос оплаты через существующий Outbox. При включённом AcquireMock `POST /api/v1/bookings/{booking_id}/pay` также возвращает `checkout_url`.
- Основная PostgreSQL хранит один резерв счёта на бронь. После подтверждённого сбоя до отправки резерв освобождается. При неизвестном результате повтор POST к провайдеру требует сверки.
- Подписанный callback поступает на `/webhook/acquiremock`. После сверки счёта существующий `ConfirmPaymentUseCase` атомарно обновляет бронь, билеты, Inbox и Outbox.
- В режиме API фронт открывает checkout и после возврата читает статус через `GET /api/v1/bookings`. [Локальный запуск](../../ui/README.md).

### Notifications

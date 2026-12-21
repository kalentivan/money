# Сервис main

Основной сервис билетной платформы. Модуль `gitlab.nordclan/multistack-go/graduation-work-4`, Go 1.27.1. Все команды выполнять из каталога `main/`.

## Команды

- `go mod tidy && go run cmd/app/main.go` — запуск (эквивалент `make app-run`).
- `make fmt`, `make vet`, `make lint` (`golangci-lint run --timeout=5m`), `make test` (`go test -race -cover ./...`).
- `make check` выполняет только `fmt + vet + lint`; тесты запускать отдельно `make test`.
- `go test -tags=integration ./...` — тесты с PostgreSQL/RabbitMQ; `go test -tags=e2e ./...` — сквозные сценарии на docker-compose. Обычный `go test -race ./...` не должен требовать Docker или внешних сервисов.
- `go generate ./internal/core/ports/...` — регенерация моков портов.

## Слои и разрешённые зависимости

| Слой | Разрешено импортировать | Запрещено |
| --- | --- | --- |
| `cmd/app` | `internal/adapters/*`, `internal/core/application/usecases`, `internal/core/ports` — только сборка DI | бизнес-правила, SQL, HTTP-хендлеры, брокер |
| `internal/core/domain` (`model`, `constants`, `services`) | stdlib, `uuid`, файлы внутри `internal/core/domain` | `ports`, адаптеры, `usecases`, `database/sql`, `net/http`, RMQ |
| `internal/core/ports` | stdlib, `internal/core/domain/model` — только интерфейсы и их типы | адаптеры, `usecases`, конкретные реализации |
| `internal/core/application/usecases` | `ports`, `domain/model`, stdlib | адаптеры, `database/sql`, `net/http`, брокер, прямой вызов других usecases (нужен другой usecase — вызывать через port) |
| `internal/adapters/in/http` | `usecases`, `ports`, `domain/model` | прямой доступ к репозиториям и SQL; бизнес-правила |
| `internal/adapters/in/rmq` | `usecases`, `ports`, `domain/model` | прямые записи в БД |
| `internal/adapters/out/postgres` | `ports`, `domain/model`, SQL/драйвер | `usecases`; реализует интерфейсы портов, владеет транзакциями и outbox |
| `internal/adapters/out/rmq` | `ports` (чтение outbox), драйвер брокера | `usecases`; публикация напрямую из обработчиков заказа |

Запрещённые стрелки: `domain → ports/adapters`, `usecases → adapters`, `ports → adapters`, `adapters/out → adapters/in`, прямой импорт `payments`/`notifications` из `main` (только через port-клиент).

## Инварианты

1. **Outbox.** Изменение состояния заказа и запись события идут только через `...WithOutbox`-метод репозитория в одной транзакции. Usecase никогда не публикует в брокер напрямую; публикует только relay из outbox.
2. **Доступ.** Проверка роли и принадлежности к объекту — в usecase. HTTP-адаптер только мапит `ErrForbidden → 403`, `ErrNotFound → 404` и не раскрывает чужие данные.
3. **Время.** В доменные методы передавать `now` явно (как в `Booking.Pay(now)` / `IsExpired(now)`); не использовать `time.Now()` внутри новых конструкторов и не использовать `time.Sleep` в юнит-тестах. Существующие `NewEvent`/`NewBooking` пока вызывают `time.Now()` внутри — при возможности привести их к тому же стилю.
4. **Идемпотентность.** Повторный webhook и повторная доставка из брокера не должны создавать второй билет или второе списание; уникальные ключи хранятся в PostgreSQL.
5. **Граница холда.** Момент `ExpiresAt` уже считается истёкшим: `Booking.Pay` и `Booking.IsExpired` используют `!now.Before(ExpiresAt)`. Оплата ровно в этот момент возвращает `ErrBookingExpired`; usecase должен перевести заказ в `failed` и инициировать возврат через шлюз. Граничный случай покрыт табличным тестом в `booking_test.go`.

## Тесты

- **Домен:** table-driven, без моков и инфраструктуры. Проверять вместимость, отмену после начала, `Pay`/`Cancel`/`MarkAsFailed`, статусы мест и точное совпадение с `ExpiresAt`. Файлы рядом с моделями в `internal/core/domain/model/`.
- **Usecases:** моки портов генерируются через `gomock` (`go.uber.org/mock/mockgen`) в `internal/mocks/ports`, assertions — `testify/require`. Сгенерированные файлы не редактировать вручную. Обязательные кейсы: успех, чужая роль → `ErrForbidden`, чужой event → `ErrNotFound`, ошибка репозитория → без сайд-эффектов, ровно одно outbox-событие. Имена: `Test<UseCase>_Execute_<case>`, табличные тесты через `t.Run`.
- **`adapters/out/postgres`:** файл с `//go:build integration`, real PostgreSQL через `testcontainers-go/modules/postgres`. Проверять атомарность outbox (откат не оставляет событие), 50 конкурентных броней одного места → ровно один победитель, освобождение просроченных холдов, идемпотентность обновлений и проверку пересечений мероприятий.
- **`adapters/in/rmq` и `adapters/out/rmq`:** тег `integration`, `testcontainers-go/modules/rabbitmq`. Проверять, что relay публикует из outbox, повторная доставка не создаёт второй билет, ack ставится только после успешной обработки.
- **`adapters/in/http`:** `httptest`. Проверять `X-User-Id`, маппинг 403/404, валидацию DTO и отсутствие чужих данных в ответе.
- **e2e:** отдельный пакет `main/tests/e2e` с тегом `e2e`, поверх docker-compose: «холд → оплата → билет», `SIGTERM`/readiness, две реплики backend.
- Новые зависимости добавлять через `go mod tidy`: `testify`, `go.uber.org/mock/mockgen`, `testcontainers-go/modules/postgres`, `testcontainers-go/modules/rabbitmq`.

## Чек-лист перед сдачей

1. `make check` (fmt, vet, lint).
2. `make test` (`go test -race -cover ./...`) — без Docker и БД.
3. Новый usecase — значит новый table-driven тест с моками портов.
4. Изменение транзакций/брокера — значит `go test -tags=integration ./...`.
5. Изменение контракта API — значит тест адаптера `in/http` и обновление OpenAPI в `internal/adapters/in/http/docs/` (`make swagger-gen`); общие архитектурные описания и ADR остаются в `docs/`.

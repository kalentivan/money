# План: входящий HTTP-адаптер (chi, Swagger, OpenTelemetry)

## Цели

- Версионированный API с префиксом `/api/v1`.
- Документация Swagger генерируется `swag` и хранится **только** в `internal/adapters/in/http/docs/`; UI и JSON отдаются с сервера.
- OpenTelemetry: серверные спаны `otelhttp`, propagation `traceparent`, `trace_id` в ошибках, OTLP-экспорт из `cmd/app`.
- Полная реализация всех прикладных ручек, для которых уже есть usecases.

## Границы (main/AGENTS.md)

- Адаптер не знает про SQL/репозитории и не содержит бизнес-правил.
- `X-User-Id` — единственный источник identity; проверка роли и принадлежности остаётся в usecase.
- HTTP мапит ошибки в статусы и не раскрывает чужие данные.
- `Now` в DTO не принимается (usecase сам подставляет время, если поле нулевое).
- Афиша (`GET /api/v1/events`) реализована отдельным usecase `event.GetAfishaUseCase`; адаптер не изобретает бизнес-логику.

## Структура

```
internal/adapters/in/http/
├── PLAN.md             # этот файл
├── doc.go              # общие swagger-аннотации
├── router.go           # chi: /healthz, /readyz, /api/v1, /api/v1/docs/*
├── server.go           # http.Server + graceful Shutdown(ctx)
├── config.go           # Addr, таймауты, HealthCheck func(ctx) error
├── dto/                # request/response с json+swagger тегами
├── handlers/           # event.go, booking.go, interfaces.go, parse.go; health/ready — в router.go
├── middleware/         # userid.go, trace.go, problem-json recoverer
├── mapper/errors.go    # error -> HTTP status + Problem JSON
├── docs/               # ГЕНЕРИРУЕМОЕ: docs.go, swagger.json, swagger.yaml
└── *_test.go
```

Пакет адаптера — `inhttp`, чтобы не конфликтовать с `net/http`.

## Маршруты

| Метод | Путь | Usecase | Успех |
| --- | --- | --- | --- |
| GET | `/api/v1/events?limit=&offset=` | `event.GetAfisha` | 200 `{events,total,limit,offset}` |
| POST | `/api/v1/events` | `event.Create` | 201 `{id}` |
| GET | `/api/v1/events/{event_id}` | `event.GetForCustomer` | 200 EventClientDTO |
| GET | `/api/v1/owner/events/{event_id}` | `event.GetForOwner` | 200 EventOwnerDTO |
| POST | `/api/v1/events/{event_id}/cancel` | `event.Cancel` | 204 |
| POST | `/api/v1/bookings` | `booking.Create` | 201 BookingDTO |
| POST | `/api/v1/bookings/{booking_id}/pay` | `booking.Pay` | 202 BookingDTO |
| POST | `/api/v1/bookings/{booking_id}/cancel` | `booking.Cancel` | 200 BookingDTO |
| POST | `/api/v1/bookings/{booking_id}/refund` | `booking.Refund` | 202 BookingDTO |
| POST | `/api/v1/bookings/{booking_id}/promo` | `booking.ApplyPromoCode` | 200 BookingDTO |
| GET | `/healthz`, `/readyz` | замыкание из cmd/app | 200 |
| GET | `/api/v1/docs/index.html`, `/api/v1/docs/swagger.json` | http-swagger | 200 |

`202` для `pay`/`refund`: запрос лишь пишет outbox, финальный статус приходит из RMQ.

## DTO и ошибки

- Request DTO: только синтаксическая валидация (UUID, обязательные поля). `Money` — `int64` в минорных единицах.
- Response DTO: явные проекции моделей без лишних полей.
- Афиша: краткий `EventAfishaItem` (без `owner_id` и схемы мест) плюс `total/limit/offset`; `limit` — 1..100, default 20, `offset >= 0`, некорректные значения — 400. `GET /api/v1/events` требует `X-User-Id` любой роли.
- Problem JSON: `type`, `title`, `status`, `detail`, `request_id`, `trace_id`.
- Маппинг `errors.Is`:

| Ошибка | Статус |
| --- | --- |
| `model.ErrForbidden` | 403 |
| `model.ErrNotFound` | 404 |
| `ErrActiveBookingsLimitExceeded`, `ErrEventOverlaps`, `ErrEventAlreadyStarted`, `ErrBookingExpired`, `ErrBookingNotPayable`, `ErrBookingNotRefundable`, `ErrBookingAlreadyPaid` | 409 |
| `ErrEventCannotBeCreated`, `ErrInvalidCapacity`, `ErrInvalidValue`, `ErrBookingCannotBeCreated`, `ErrBookingApplyPromo`, `ErrBookingPay`, `ErrBookingCancel` | 422 |
| битый JSON/UUID, пустые поля | 400 |
| всё остальное | 500 без деталей наружу |

## OpenTelemetry

- `otelhttp.NewHandler(NewRouter(...), "main-http", WithFilter(...))` вокруг chi, health/docs исключены из инструментации.
- Атрибут `http.route` из `chi.RouteContext(ctx).RoutePattern()`.
- `trace_id` берётся из `trace.SpanFromContext(ctx)`.
- В `cmd/app`: `TracerProvider` + OTLP-gRPC exporter, `otel.SetTracerProvider`, `Shutdown` на контексте; при пустом `OTEL_EXPORTER_OTLP_ENDPOINT` провайдер создаётся без exporter-а.

## Сервер и конфиг

- `http.Server` с `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`.
- `Run(ctx)` graceful `Shutdown` с отдельным таймаутом; замена заглушки `runWeb`.
- `/readyz` через `HealthCheck func(context.Context) error`, который в `cmd/app` является замыканием на `pool.Ping`.
- Env: `MAIN_HTTP_ADDR`, таймауты, `MAIN_HTTP_DOCS_ENABLED`, стандартные `OTEL_*`. Только `.env.example`, без секретов.

## Swagger

- Общие аннотации в `doc.go`: `@title`, `@version v1`, `@BasePath /api/v1`, `@securityDefinitions.apikey UserId` (`X-User-Id`).
- `make swagger-gen`: `swag init -g internal/adapters/in/http/doc.go -d . -o internal/adapters/in/http/docs --parseInternal --parseDependency --generatedTime=false` (`-d .` нужен, чтобы swag нашёл DTO по всему модулю; `-d internal/adapters/in/http` ломает разбор путей).
- UI: `/api/v1/docs/index.html`; spec: `/api/v1/docs/swagger.json` через `docs.SwaggerInfo.ReadDoc()`.
- CI-проверка расхождения сгенерированного контракта.

## Тесты и документация

- `httptest` на все ручки: успех, 401 при битом `X-User-Id`, 403/404, валидация, отсутствие чужих данных, `404` для `/api/v2`, `trace_id` в ошибке. Для афиши отдельно проверяются дефолты `limit=20`/`offset=0`, явные значения, 400 на некорректные query-параметры и отсутствие `owner_id`/`seats` в JSON.
- `sdk/tracetest` — проверка спана `otelhttp`.
- Обновить `main/AGENTS.md` (п. 5), `docs/architecture/description.md`, добавить ADR.
- Финал: `cd main && make check && make test`.

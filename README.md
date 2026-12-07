# Money — билетная платформа с AcquireMock

Сохранены доменные модели, use cases и порты оригинального Go-приложения. HTTP
вызывает application layer; PostgreSQL реализует репозитории и транзакционные
Inbox/Outbox. AcquireMock работает отдельным сервисом со своей базой, исходным
checkout и небольшим расширением для идемпотентности и возвратов.

## Запуск

Требуется Docker Desktop с Linux containers и Docker Compose v2. На Windows 11
распакуйте проект, откройте PowerShell в каталоге с `docker-compose.yml` и выполните:

```powershell
docker compose up -d --build
```

При первом запуске скачиваются образы и зависимости. `.env` необязателен: в Compose
есть значения для локального стенда. Для настройки скопируйте `.env.example` в
`.env`. Не включайте локальный стенд с тестовыми паролями в публичный доступ.

| Сервис | Адрес |
| --- | --- |
| Интерфейс и API приложения | http://localhost:8080 |
| Checkout AcquireMock | http://localhost:8000 |
| Swagger AcquireMock | http://localhost:8000/docs |
| RabbitMQ Management | http://localhost:15672 |

RabbitMQ: пользователь `money`, пароль из `RABBITMQ_PASSWORD` (локально
`local-rabbit-only`). PostgreSQL не публикуется на хост. Volumes `ticketing_data`,
`payment_data`, `rabbit_data` сохраняют данные после перезапуска.

## Бронирование, оплата и возврат

1. Откройте приложение, войдите как один из двух тестовых покупателей.
2. Выберите места одного мероприятия и создайте бронь. Сервер вычисляет сумму по
   ценам мест, ограничивает число активных броней и удерживает места на 10 минут.
3. Нажмите «Оплатить». Заявка проходит через Outbox и RabbitMQ; браузер открывает
   исходный checkout AcquireMock. Если очередь временно недоступна, заявка сохранена.
4. Карта `4444 4444 4444 4444`, срок `12/29`, CVV `123`, любой тестовый email,
   OTP `1234`. Почта для локального сценария не нужна.
5. После webhook и подтверждения через очередь появятся оплаченная бронь и код
   билета. Переход на страницу успеха сам по себе ничего не подтверждает.
6. Для неоплаченной брони доступна отмена. Для оплаченной — возврат до часа перед
   началом мероприятия. Деньги возвращает AcquireMock, затем подтверждение
   переводит билеты в `refunded` и освобождает места.

Тестовые пользователи:

| Роль | X-User-Id |
| --- | --- |
| Покупатель Иван | `20000000-0000-4000-8000-000000000001` |
| Покупатель Мария | `20000000-0000-4000-8000-000000000002` |
| Организатор Ольга | `10000000-0000-4000-8000-000000000001` |
| Контролёр Пётр | `30000000-0000-4000-8000-000000000001` |

`X-User-Id` поддерживает исходный контракт только при `TRUST_USER_HEADER=true`.
Демо-вход и фиксированный OTP управляются отдельными флагами. Для внешнего
развёртывания отключите демо-вход и фиксированный OTP, поставьте доверенный
аутентифицирующий proxy, который удаляет пользовательский `X-User-Id` и выставляет
проверенный ID, либо отключите приём заголовка. Это локальная интеграция мок-шлюза,
не подключение реального эквайринга.

## Структура

- `main/internal/core/domain` — оригинальная бизнес-модель;
- `main/internal/core/application/usecases/booking` — создание, оплата, подтверждение,
  отмена, промокоды, запрос и подтверждение возврата;
- `main/internal/core/application/usecases/event` — оригинальные сценарии мероприятий;
- `main/internal/core/application/usecases/integration` — шлюз, чтение и сессии;
- `main/internal/adapters/out/postgres` — все SQL и транзакционные репозитории;
- `main/internal/adapters/in/rmq`, `out/rmq` — consumers и Outbox relay;
- `main/internal/adapters/in/http` — HTTP и встроенный интерфейс;
- `payments/acquiremock` — исходный AcquireMock, лицензия и расширение;
- `migrations/db` — последовательные SQL-миграции;
- `docs/openapi.yaml`, `INTEGRATION.md` — контракты и детали восстановления.

В исходных материалах frontend отсутствовал: `ui` содержал только описание.
Функциональный интерфейс встроен в основной backend и использует его API и БД.
Старый `go-demo` оставлен для истории; Compose его не запускает.

## Миграции и обновление

Backend применяет миграции при старте под advisory lock и хранит SHA256 в
`schema_migrations`. Первые три SQL-файла сохранены. Старые volumes с уже созданной
схемой автоматически принимаются под управление мигратора. `0004_integration.sql`
добавляет поля, сессии и ограничения, сохраняя заказы и платежи.

Перед обновлением существующего стенда сохраните дампы обеих БД. База AcquireMock
сохраняет прежний major PostgreSQL 15, билетная БД — 17; смены major поверх старого
volume нет. Не выполняйте `docker compose down -v` для обычного обновления.
Если проверка уникальных живых билетов выявит старые дубликаты, миграция завершится
ошибкой и откатится: такие данные нужно сверить, а не автоматически удалять.

## Проверки

Go 1.23.2 или совместимая более новая версия; модуль и Docker builder согласованы.
Из каталога `main`:

```bash
make check
make test
go build ./...
```

`make check` требует `golangci-lint` v2.1.6. Интеграционные тесты используют отдельную
пустую тестовую БД, применяют миграции и создают тестовые данные:

```bash
TEST_DATABASE_URL='postgres://user:password@localhost:5432/money_test?sslmode=disable' go test -race -tags=integration ./...
```

Для тестов реального checkout задайте также `TEST_GATEWAY_URL` и запустите отдельный
AcquireMock с `GATEWAY_API_TOKEN=integration-token`, `WEBHOOK_SECRET=integration-secret`,
`TICKETING_WEBHOOK_URL=http://127.0.0.1:59999/webhook`,
`TICKETING_APP_URL=http://localhost:8080`, фиксированным OTP и локальными cookies.
Порт 59999 занимает HTTP-приёмник теста. Тестовые БД не должны быть рабочими.

Полный сценарий с RabbitMQ поверх запущенного Compose:

```bash
go test -tags=e2e -v ./tests/e2e
```

GitHub Actions содержит проверки Go и отдельный запуск Compose с этим сценарием.
Фактически проведённые проверки и ограничения среды перечислены в
`docs/VALIDATION.md`.

## Диагностика

```bash
docker compose ps
docker compose logs --tail=150 ticketing-main payment-mock rabbitmq
docker compose exec ticketing-db psql -U money -d main -c "SELECT message_type,attempts,available_at FROM outbox WHERE published_at IS NULL ORDER BY id;"
docker compose exec ticketing-db psql -U money -d main -c "SELECT booking_id,status,gateway_payment_id FROM booking_payments ORDER BY updated_at DESC LIMIT 20;"
```

Счёт в `creating`: проверьте очередь `ticketing.payments`, доступность шлюза и
совпадение `GATEWAY_API_TOKEN`. Деньги приняты, билета ещё нет: проверьте webhook,
очередь `ticketing.confirmations`, затем `*.dead`. Ошибка подписи: проверьте
`WEBHOOK_SECRET` с обеих сторон. После простоя обработчики переподключаются,
Outbox и durable queues продолжают работу, recovery сверяет состояние шлюза.
Повреждённые сообщения попадают в `*.dead`; способ повторной доставки описан в
`INTEGRATION.md`. При ошибке карты текущий счёт может остаться терминальным:
отмените бронь и создайте новую.

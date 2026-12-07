# Только модуль оплаты AcquireMock

Проект возвращён к исходной структуре `507843d`. Здесь нет самостоятельного
стенда: без нового UI, серверов, Docker Compose, локального эквайринга,
реализаций репозиториев броней/мероприятий и инфраструктуры RabbitMQ.
`main/cmd/app` остаётся исходной точкой входа, а не новым приложением.

Добавлено пять небольших production-файлов:

| Файл в main/internal | Зачем |
| --- | --- |
| core/ports/payment.go | Контракты клиента и хранения счёта |
| core/application/usecases/payment/invoice.go | Сумма из брони, создание и сверка счёта |
| adapters/out/acquiremock/client.go | HTTP-клиент внешнего AcquireMock |
| adapters/out/postgres/payment.go | Только связь брони с внешним платежом |
| adapters/in/http/payment_webhook.go | Подпись и вызов существующего ConfirmPaymentUseCase |

## Подключение в основном приложении

Примените `payments/migrations/001_invoices.sql` в существующей БД. Миграция
добавляет только `payment_invoices`; она не изменяет заказы, места и билеты.
В `main/` исходный импорт `"uuid"` исправлен на существующую библиотеку
`github.com/google/uuid`, а `uuid.Nil()` — на `uuid.Nil`, иначе тесты не собираются.
Оригинальная бизнес-логика use cases не изменена.

```go
client := &acquiremock.Client{
    BaseURL: "http://acquiremock:8000",
    PublicURL: "http://localhost:8000",
    WebhookURL: "http://application/webhook",
    ReturnURL: "http://application/booking",
}
invoices := &postgres.InvoiceRepository{DB: db}
payments := &payment.Service{
    Bookings: bookingRepository, Invoices: invoices,
    Gateway: client, Currency: "RUB",
}
webhook := &httpadapter.PaymentWebhook{
    Secret: webhookSecret, Payments: payments,
    Confirm: booking.NewConfirmPaymentUseCase(bookingRepository, inboxRepository),
}
// Зарегистрировать webhook в существующем router на POST /webhook.
// В имеющемся consumer booking.pay.request:
invoice, err := payments.CreateInvoice(ctx, bookingID, time.Now())
// Вернуть invoice.PageURL пользователю через существующее API.
```

Сначала существующий `PayUseCase` проверяет владельца и создаёт
`booking.pay.request`. `CreateInvoice` вызывается из доверенного обработчика этого
события, загружает бронь и берёт цену из БД, не из клиентского JSON. Перед выдачей
ссылки существующее API проверяет владельца. После запроса оплаты стоимость
брони должна быть зафиксирована основным приложением.

Webhook сверяет подпись HMAC-SHA256, внешний ID, reference и сумму, затем вызывает
оригинальный `ConfirmPaymentUseCase`. Билеты, статус, Inbox и Outbox сохраняет
имеющийся BookingRepository по его исходному контракту. Сам модуль эти таблицы
не пишет. Повторный callback использует тот же message_id и не выдаёт второй билет.

## Контракт внешнего AcquireMock

Используется реальный upstream `POST /api/create-invoice` с `amount`, `reference`,
`webhookUrl`, `redirectUrl`; ответ `pageUrl`. Сам сервис не включён в этот проект.
Код модуля целиком на Go. Валюту нужно одинаково настроить с обеих сторон:
upstream не включает её в callback; если она передана, модуль проверяет её.
Единицу amount согласуйте с версией провайдера и существующими ценами, конвертация
модулем не выполняется.

Upstream не гарантирует идемпотентность создания счёта: поэтому модуль сначала
фиксирует единственную попытку. Если ответ потерян, повтор возвращает
`ErrInvoiceCreating`, а не создаёт ещё один счёт. Найденный при сверке внешний ID
можно сохранить через InvoiceRepository.Save; без сверки не удаляйте попытку.
Реализация API возврата внешнего провайдера в этот минимальный модуль не входит;
исходные RefundUseCase и события возврата остаются в основном проекте.

## Проверки

Из `main/`: `make check`, `make test`, `go build ./...`.
Для SQL-адаптера: `TEST_DATABASE_URL=<отдельная пустая БД> go test -tags=integration ./...`.
Тесты проверяют конкурентное создание, повторные callback, подпись, сумму,
валюту и неопределённый ответ провайдера. pgx используется в integration-тесте
как драйвер; production-адаптер принимает уже созданный `*sql.DB` приложения.

Для сегодняшней демонстрации с настоящим внешним AcquireMock см.
[DEMO.md](DEMO.md). Сценарий изолирован в тестах и не достраивает приложение.

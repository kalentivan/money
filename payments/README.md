# AcquireMock

`payments` — Go-адаптер к тестовому шлюзу AcquireMock. Адаптер отправляет HTTP-запрос на создание счёта и читает подписанный callback после оплаты. Тестовую оплату, включая страницу checkout и ввод карты, имитирует сам AcquireMock. Адаптеру достаточно UUID брони и суммы. RabbitMQ, хранение счёта и обновление брони обслуживает основное приложение. Для запуска связки с веб-интерфейсом см. [руководство](../ui/README.md).

## Подключение

Модуль `gitlab.nordclan/multistack-go/graduation-work-4/payments` лежит в `payments/`. Ему нужен Go 1.27.1. При локальной интеграции можно подключить `main/` и `payments/` в один `go.work`. Импорт пакета выглядит так:

```go
import "gitlab.nordclan/multistack-go/graduation-work-4/payments"
```

### `NewClient(config)`

Вызывается один раз при запуске. Клиент можно использовать из нескольких горутин.

```go
client, err := payments.NewClient(payments.Config{
    BaseURL:    "http://acquiremock:8000",
    PublicURL:  "http://localhost:8000",
    WebhookURL: "http://app:8080/webhook",
    ReturnURL:  "http://localhost:8080/bookings",
})
if err != nil {
    return err
}
```

| Поле | Что передать |
| --- | --- |
| `BaseURL` | Адрес шлюза, доступный основному приложению. |
| `PublicURL` | Адрес шлюза для браузера. Пропустите, если браузеру доступен `BaseURL`. |
| `WebhookURL` | Адрес POST-обработчика в приложении, доступный **из шлюза**. |
| `ReturnURL` | Страница приложения, куда шлюз вернёт браузер после checkout. Итог оплаты подтверждается по webhook. |

### `client.CreateInvoice(ctx, bookingID, amount)`

Передайте стандартный `uuid.UUID` брони и положительную сумму `int64`, рассчитанную приложением. Для AcquireMock `1500` означает 1500 единиц настроенной валюты. Адаптер не конвертирует сумму и не берёт её из запроса покупателя.

```go
invoice, err := client.CreateInvoice(ctx, bookingID, 1500)
if err != nil {
    return err
}
// invoice.PaymentID   — внешний UUID счёта, сохранить вместе с UUID брони и суммой.
// invoice.CheckoutURL — ссылка на оплату, вернуть покупателю.
```

Успех означает, что создан счёт, ожидающий оплаты. Resty отправляет один `POST /api/create-invoice` с таймаутом 10 секунд. `reference` равен UUID брони. Валюта задаётся настройкой AcquireMock. Код не получает реквизиты карты.

| Результат | Что делать в приложении |
| --- | --- |
| `ErrInvalidInvoice` | Исправить UUID брони или сумму. Шлюз не вызывался. |
| `ErrInvoiceNotSent` | Ошибка до отправки, например шлюз не слушал порт. Вызов можно повторить после восстановления шлюза, если бронь ещё активна. |
| HTTP-ошибка или потерянный ответ | Счёт мог быть создан. Сохранить резерв и сверить состояние по UUID брони у провайдера перед повторной отправкой. |

Для проверки ошибок используйте `errors.Is`. Тип `*payments.HTTPError` доступен через `errors.As` и содержит `StatusCode`. Конкурентные повторы и сохранение счёта координирует приложение. `CreateInvoice` не повторяет POST автоматически.

### `payments.ReadPaidWebhook(request, secret)`

Вызовите в POST-обработчике `WebhookURL`. `secret` берётся из конфигурации и должен совпадать с `WEBHOOK_SECRET` у AcquireMock. Функция читает тело запроса, проверяет подпись и `X-Payment-ID`, принимает статус `paid` и возвращает `PaidPayment`.

```go
paid, err := payments.ReadPaidWebhook(r, webhookSecret)
if err != nil {
    // ErrInvalidSignature → 403, ErrInvalidWebhook → 400.
    return
}
// paid.PaymentID — UUID счёта для поиска и идемпотентной обработки.
// paid.BookingID  — UUID брони из reference.
// paid.Amount     — сумма подтверждённой оплаты.
// paid.Currency   — валюта из callback, если шлюз её прислал.
```

До смены статуса сверьте UUID счёта, UUID брони, сумму и валюту с сохранённой записью. Если валюта отсутствует, используйте согласованную с провайдером настройку. После успешной записи или при повторной доставке уже обработанного события верните `2xx`. Создание билета, статус брони и Inbox/Outbox остаются на стороне приложения. API возврата в адаптере отсутствует.

### `payments.WithCorrelationID(ctx, id)`

Необязательная функция для передачи уже имеющегося идентификатора операции. Например, HTTP-слой передаёт свой request ID, а обработчик очереди может передать ID сообщения. Клиент отправляет `X-Correlation-ID` и пишет тот же ID в журнал. Без явного ID берётся ID трейса, а при его отсутствии создаётся UUID. `traceparent` передаётся через OpenTelemetry с propagator, настроенным в приложении.

## Проверки

```sh
cd payments
go test -race ./...
go vet ./...
```

Тесты поднимают локальный HTTP-шлюз и проверяют контракт создания счёта, поведение при отказе соединения, передачу trace и correlation ID, проверку подписи и отклонение изменённого callback. Внешние сервисы для этих тестов не требуются.

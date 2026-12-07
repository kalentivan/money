# Что можно показать сегодня

Приложенный `graduation-work-4-dev(3).zip` совпадает с исходным снимком `507843d`
по содержимому исходников (отличается только отсутствием корневого `.env.example`).
В нём ещё не реализованы HTTP/БД/очереди. Платёжный модуль совместим с его
оригинальными интерфейсами, но весь сайт бронирования пока не запускается.

Для демонстрации добавлен **тест**, который соединяет:

1. Оригинальные CreateUseCase и PayUseCase.
2. Наш модуль и настоящую PostgreSQL-таблицу payment_invoices.
3. Настоящий внешний AcquireMock, его checkout, карту и сгенерированный OTP.
4. Реальный подписанный webhook обратно в наш HTTP-адаптер.
5. Оригинальный ConfirmPaymentUseCase, выдачу одного билета и повтор callback.

Бронирование, события и Inbox обслуживают **тестовые адаптеры в `_test.go`**,
поскольку их production-реализации команда ещё пишет. Статус paid и билет
проверяются в этих адаптерах, а не в готовом production-репозитории билетов.
Таблица платежей и внешний эквайринг настоящие. RabbitMQ здесь не участвует:
тест сам передаёт результат booking.pay.request модулю. Это демонстрация
интеграции платёжного компонента, а не готовности всей платформы.

## Автоматический показ — одна команда

Нужен Docker Desktop, Linux containers. В PowerShell из корня проекта:

```powershell
docker compose -f payments/tests/compose.yml up --build --renew-anon-volumes --abort-on-container-exit --exit-code-from check
```

Запускаются отдельный тестовый PostgreSQL с двумя БД, внешний AcquireMock
из закреплённого upstream-коммита и контейнер с Go-тестом. Python-код сервиса
не копируется в наш проект: это язык **внешнего провайдера**, не нашего модуля.
Тест автоматически вводит карту и считывает тестовый OTP из БД самого провайдера;
такое чтение используется только в проверке, не в production-модуле.

Ожидаемый результат в логе check: шаги 1–6 и `PASS`. При ошибке команда вернёт
ненулевой код. Перед повторным сценарием очистите тестовую БД:

```powershell
docker compose -f payments/tests/compose.yml down -v
```

Эта команда удаляет только контейнеры и volumes тестового проекта
`payment-check`. Рабочие БД приложения к этому Compose не подключены.

## Ручной показ в браузере

```powershell
$env:PAYMENT_MANUAL = "true"
docker compose -f payments/tests/compose.yml up --build --renew-anon-volumes --abort-on-container-exit --exit-code-from check
```

Go-тест выведет ссылку `http://localhost:18000/checkout/...` и будет ждать 5 минут.
Откройте её в браузере, введите карту `4444 4444 4444 4444`, срок `12/29`, CVV `123`
и тестовый email. Сгенерированный OTP появится в логах сервиса acquiremock —
SMTP на этом стенде не настроен. После подтверждения в логе check появятся
подписанный callback, статус paid, UUID билета и проверка повторной доставки.

После показа:

```powershell
docker compose -f payments/tests/compose.yml down -v
Remove-Item Env:PAYMENT_MANUAL -ErrorAction SilentlyContinue
```

Стенд использует внешний порт `18000`, чтобы не конфликтовать с другими
локальными сервисами на `8000`. Внутри Docker AcquireMock по-прежнему слушает
`8000`. Если `18000` тоже занят, перед запуском задайте другой свободный порт:

```powershell
$env:ACQUIREMOCK_TEST_PORT = "18001"
```

Compose одновременно изменит опубликованный порт и ссылки checkout.
Для OTP в ручном режиме откройте второе окно PowerShell из корня проекта:

```powershell
docker compose -f payments/tests/compose.yml logs -f acquiremock
```

## Запуск в фоне

Флаг `-d` нельзя сочетать с `--abort-on-container-exit` и `--exit-code-from`.
В фоновом режиме используйте отдельную команду и затем откройте логи:

```powershell
docker compose -f payments/tests/compose.yml up -d --build --renew-anon-volumes
docker compose -f payments/tests/compose.yml logs -f check acquiremock
```

`PAYMENT_MANUAL=true` включает тот же ручной сценарий; без него тест оплатит
счёт автоматически. После `PASS` контейнер `check` завершается, а БД и провайдер
продолжают работать. `Ctrl+C` прекращает просмотр логов. Результат контейнера:

```powershell
docker compose -f payments/tests/compose.yml ps -a check
```

Успех — `Exited (0)` вместе с `PASS` в логах. После проверки остановите тестовый
стенд командой `docker compose -f payments/tests/compose.yml down -v`.

## Если сервисы уже запущены отдельно

Из main, с отдельной **пустой** тестовой БД:

```powershell
$env:ACQUIREMOCK_URL = "http://localhost:8000"
$env:ACQUIREMOCK_WEBHOOK_URL = "http://host.docker.internal:8091/webhook"
$env:PAYMENT_WEBHOOK_SECRET = "<тот же WEBHOOK_SECRET у провайдера>"
$env:PAYMENT_TEST_DATABASE_URL = "postgres://.../empty_test_db?sslmode=disable"
$env:ACQUIREMOCK_DATABASE_URL = "postgres://.../acquiremock_db?sslmode=disable"
go test -race -tags=acquiremock -run TestExternalAcquireMock -count=1 -v ./tests/payment
```

Если провайдер и тест запущены на одном хосте без Docker, callback URL обычно
`http://127.0.0.1:8091/webhook`. Для ручного режима задайте PAYMENT_MANUAL=true;
доступ Go-теста к БД провайдера тогда не требуется.

## Что ещё нужно для итогового приложения

Команда подключает существующий BookingRepository с атомарным сохранением
брони/мест/билетов/Inbox/Outbox, имеющийся router и обработчик booking.pay.request.
Конкретные строки сборки модуля приведены в README.md этой папки. В прикладном
коде не требуется новый сервис бронирования, новый UI или новый эквайринг.

Этот проверочный сценарий не добавляет production-функции в проект.

## Фактически проверено 8 декабря 2026

Автоматический сценарий выполнен с race detector против неизменённого upstream
AcquireMock `26f47bc` и PostgreSQL 16.2. Получен настоящий подписанный callback;
оригинальный ConfirmPaymentUseCase выдал один билет, повтор callback оставил
один билет. Счёт в БД провайдера имеет статус paid, повторное создание вернуло
тот же внешний ID. Проверка завершилась PASS.

В этой среде сервисы запущены напрямую, поскольку Docker отсутствует. Тестовый
Compose разобран и проверен статически, но здесь не выполнялся. Ручной показ в
браузере также не выполнялся; автоматический тест прошёл через те же формы.

# Ticketing UI

Vite запускает интерфейс на `http://localhost:5173` и проксирует `/api` в основной Go-сервис на `127.0.0.1:8080`. Без `VITE_USE_REAL_API=true` доступна демонстрация с тестовыми данными.

## Оплата через AcquireMock на Windows

Команды рассчитаны на Docker Desktop, Node.js 22.13+ и Go 1.27.1. Выполняйте их из корня ветки с интеграцией. Если PostgreSQL уже опубликован на `15432`, сохраните это значение в `main/.env`.

### Go и AcquireMock

Скопируйте `main/.env.example` в `main/.env`, если файла ещё нет. Добавьте или обновите настройки платежей. Для секрета используйте своё локальное значение.

```dotenv
MAIN_PAYMENT_BASE_URL=http://127.0.0.1:8000
MAIN_PAYMENT_WEBHOOK_URL=http://host.docker.internal:8080/webhook/acquiremock
MAIN_PAYMENT_RETURN_URL=http://localhost:5173/my-bookings
MAIN_PAYMENT_WEBHOOK_SECRET=replace-with-local-secret
MAIN_PAYMENT_CURRENCY=RUB
```

```powershell
cd main
$env:PROJECT_ROOT = (Get-Location).Path.Replace('\', '/')
Get-Content .env | ForEach-Object {
    if ($_ -match '^([A-Z_][A-Z0-9_]*)=(.*)$') {
        Set-Item -Path "Env:$($Matches[1])" -Value $Matches[2]
    }
}
$compose = @('--env-file', '.env', '-f', 'deploy/docker-compose.yaml')
docker compose @compose up -d --wait main-postgres main-rabbitmq
$dsn = "postgres://${env:MAIN_POSTGRES_USER}:${env:MAIN_POSTGRES_PASSWORD}@main-postgres:5432/${env:MAIN_POSTGRES_DB}?sslmode=disable"
docker compose @compose run --rm main-postgres-migrate -path /migrations -database $dsn up
docker compose -f ../payments/compose.yaml up -d --build
go run ./cmd/app
```

Миграция `0004` создаёт связь заказа со счётом. AcquireMock использует отдельную тестовую БД. Если появится `payment checkout unavailable`, проверьте `http://127.0.0.1:8000/health` и доступность webhook из контейнера. После потери ответа приложение содержит резерв до сверки состояния с провайдером.

### Веб-интерфейс

Во втором PowerShell из корня репозитория запустите команды ниже. Они используют имена пользователей из стартовой миграции и настройки PostgreSQL из `main/.env`.

```powershell
Get-Content main/.env | ForEach-Object {
    if ($_ -match '^([A-Z_][A-Z0-9_]*)=(.*)$') {
        Set-Item -Path "Env:$($Matches[1])" -Value $Matches[2]
    }
}
$env:VITE_CLIENT_ID = (docker exec ticketing-main-postgres psql -U $env:MAIN_POSTGRES_USER -d $env:MAIN_POSTGRES_DB -Atc "SELECT id FROM users WHERE name = 'ivan.cl';").Trim()
$env:VITE_OWNER_ID = (docker exec ticketing-main-postgres psql -U $env:MAIN_POSTGRES_USER -d $env:MAIN_POSTGRES_DB -Atc "SELECT id FROM users WHERE name = 'olga.ow';").Trim()
$env:VITE_USE_REAL_API = 'true'
cd ui
npm.cmd ci
npm.cmd run dev -- --strictPort
```

1. Откройте `http://localhost:5173`. Если база пустая, войдите как организатор и создайте мероприятие с будущей датой.
2. Войдите как покупатель, выберите места и нажмите **Забронировать**, затем **Оплатить**. Браузер откроет checkout.
3. Для теста используйте карту `4444 4444 4444 4444`, срок `12/29`, CVV `123` и тестовый email. Код подтверждения виден в `docker compose -f payments/compose.yaml logs acquiremock`, если запустить команду из корня с тем же секретом в окружении. Можно также читать `docker logs` контейнера AcquireMock.
4. Вернитесь из checkout в **Мои заказы**. Статус появится после проверенного webhook. Приложение выдаёт билеты по существующей транзакции подтверждения и дедуплицирует повторный webhook.

Связка предназначена для локального тестового AcquireMock. При подключённом AcquireMock кнопка «Вернуть билет» выполняет тестовый возврат в Go-приложении. Бронь и билеты получают статус «Возвращён», места снова доступны. В AcquireMock операция не отправляется. Организаторская статистика и контроль билетов на фронте пока демонстрационные.

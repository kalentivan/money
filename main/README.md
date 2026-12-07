Основной Go-сервис билетной платформы. Запуск всей системы описан в корневом
README.md. Локальный запуск из этого каталога: задайте DATABASE_URL, RABBITMQ_URL,
WEBHOOK_SECRET, GATEWAY_API_TOKEN и URL AcquireMock, затем `go run ./cmd/app`.
Миграции применяются автоматически. Проверки: `make check`, `make test`,
`go test -tags=integration ./...`, `go test -tags=e2e ./tests/e2e`.
Go 1.23.2, golangci-lint v2.1.6. Детали тестовых сред — в корневом README.

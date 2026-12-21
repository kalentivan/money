include .env
export

export PROJECT_ROOT=$(CURDIR)

DC = docker compose
COMPOSE_FILE = deploy/docker-compose.yaml


.PHONY: app-run 
.PHONY: db-up db-down db-cleanup migrate-create migrate-up migrate-down 
.PHONY: rmq
.PHONY: fmt vet lint test check

app-run:
	go mod tidy && \
	go run cmd/app/main.go

db-up:
	@${DC} -f ${COMPOSE_FILE} up -d main-postgres

db-down:
	@${DC} down main-postgres

db-cleanup:
	@read -p "Are you sure? [y/N]: " ans; \
	if [ "$$ans" = "y" ]; then \
		${DC} down main-postgres && \
		rm -rf out/pgdata && \
		echo "main-postgres data cleaned"; \
	else \
		echo "Cleanup cancelled"; \
	fi

migrate-create:
	@if [ -z "$(seq)" ]; then \
		echo "Required param 'seq'. For example: make migrate-create seq=init"; \
		exit 1; \
	fi; \
	${DC} -f ${COMPOSE_FILE} run --rm main-postgres-migrate \
		create \
		-ext sql \
		-dir //migrations \
		-seq "$(seq)"

migrate-up:
	@make migrate-action action=up

migrate-down:
	@make migrate-action action=down

migrate-action:
	@${DC} -f ${COMPOSE_FILE} run --rm main-postgres-migrate \
		-path //migrations \
		-database postgres://${MAIN_POSTGRES_USER}:${MAIN_POSTGRES_PASSWORD}@main-postgres:5432/${MAIN_POSTGRES_DB}?sslmode=disable \
		-verbose \
		"$(action)"

rmq:
	@${DC} -f ${COMPOSE_FILE} up -d main-rabbitmq

swagger-gen:
	@${DC} -f ${COMPOSE_FILE} run --rm swagger \
		init \
		-g internal/adapters/in/http/doc.go \
		-d . \
		-o internal/adapters/in/http/docs \
		--parseInternal \
		--parseDependency \
		--generatedTime=false


fmt:
	go fmt ./...

vet:
	go vet ./...

lint:
	golangci-lint run --timeout=5m

test:
	go test -race -cover ./...

check: fmt vet lint

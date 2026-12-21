include .env
export

export PROJECT_ROOT=$(CURDIR)

.PHONY: app-run 
.PHONY: fmt vet lint test check

app-run:
	go mod tidy && \
	go run cmd/app/main.go

fmt:
	go fmt ./...

vet:
	go vet ./...

lint:
	golangci-lint run --timeout=5m

test:
	go test -race -cover ./...

check: fmt vet lint

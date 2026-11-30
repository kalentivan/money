export PROJECT_ROOT=$(CURDIR)


.PHONY: app-run fmt vet lint test check

app-run:
	go run ./cmd/app
fmt:
	go fmt ./...

vet:
	go vet ./...

lint:
	golangci-lint run --timeout=5m

test:
	go test -race -cover ./...

check: fmt vet lint

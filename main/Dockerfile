FROM golang:1.23.2-alpine AS build
WORKDIR /src
COPY main/go.mod main/go.sum ./
RUN go mod download
COPY main/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ticketing ./cmd/app
FROM alpine:3.22
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app
COPY --from=build /ticketing /ticketing
COPY migrations/db /migrations
USER app
ENV MIGRATIONS_DIR=/migrations
EXPOSE 8080
ENTRYPOINT ["/ticketing"]

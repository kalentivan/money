FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ticketing ./cmd/app

FROM alpine:3.22
RUN adduser -D -u 10001 app
USER app
COPY --from=build /ticketing /ticketing
EXPOSE 8080
ENTRYPOINT ["/ticketing"]

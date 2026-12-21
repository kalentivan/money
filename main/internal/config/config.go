// Package config загружает конфигурацию основного сервиса из переменных
// окружения. Пакет используется только на уровне сборки (cmd/app).
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Postgres содержит параметры подключения к PostgreSQL и настройки пула pgx.
type Postgres struct {
	DSN               string
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
}

// RabbitMQ содержит параметры подключения к брокеру и адрес exchange для outbox-relay.
type RabbitMQ struct {
	URL          string
	Exchange     string
	ExchangeKind string
	Heartbeat    time.Duration
}

// Relay содержит настройки фонового процесса публикации outbox.
type Relay struct {
	Interval       time.Duration
	BatchSize      int
	MaxAttempts    int32
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
	PublishTimeout time.Duration
}

// HTTP содержит настройки входящего HTTP-адаптера.
type HTTP struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	DocsEnabled       bool
}

// Tracing содержит настройки OpenTelemetry из стандартных переменных OTEL_*.
type Tracing struct {
	Endpoint    string
	ServiceName string
	Sampler     string
	SamplerArg  string
	Insecure    bool
}

type Payment struct {
	BaseURL, PublicURL, WebhookURL, ReturnURL, WebhookSecret, Currency string
}

// Config — полная конфигурация сервиса.
type Config struct {
	Payment  Payment
	Postgres Postgres
	RabbitMQ RabbitMQ
	Relay    Relay
	HTTP     HTTP
	Tracing  Tracing
}

const (
	defaultExchange     = "ticketing"
	defaultExchangeKind = "topic"

	defaultInterval       = 200 * time.Millisecond
	defaultBatchSize      = 100
	defaultMaxAttempts    = 10
	defaultBaseBackoff    = time.Second
	defaultMaxBackoff     = time.Minute
	defaultPublishTimeout = 5 * time.Second
	defaultHeartbeat      = 10 * time.Second

	defaultPGHost = "localhost"
	defaultPGPort = 5432
	defaultPGDB   = "main"
	defaultPGUser = "postgres"
	defaultPGPass = "postgres"

	defaultRMQHost = "localhost"
	defaultRMQPort = 5672

	defaultHTTPAddr              = ":8080"
	defaultHTTPReadHeaderTimeout = 5 * time.Second
	defaultHTTPReadTimeout       = 10 * time.Second
	defaultHTTPWriteTimeout      = 30 * time.Second
	defaultHTTPIdleTimeout       = 60 * time.Second
	defaultHTTPShutdownTimeout   = 10 * time.Second

	defaultOTelServiceName = "main"
	defaultOTelSampler     = "parentbased_always_on"
	defaultOTelSamplerArg  = "1"
)

// Load читает конфигурацию из окружения и проверяет её.
func Load() (Config, error) {
	pg, err := loadPostgres()
	if err != nil {
		return Config{}, err
	}
	rmq, err := loadRabbitMQ()
	if err != nil {
		return Config{}, err
	}
	relay, err := loadRelay()
	if err != nil {
		return Config{}, err
	}
	httpCfg, err := loadHTTP()
	if err != nil {
		return Config{}, err
	}
	tracing, err := loadTracing()
	if err != nil {
		return Config{}, err
	}

	cfg := Config{Postgres: pg, RabbitMQ: rmq, Relay: relay, HTTP: httpCfg, Tracing: tracing,
		Payment: Payment{
			BaseURL: os.Getenv("MAIN_PAYMENT_BASE_URL"), PublicURL: os.Getenv("MAIN_PAYMENT_PUBLIC_URL"),
			WebhookURL: os.Getenv("MAIN_PAYMENT_WEBHOOK_URL"), ReturnURL: os.Getenv("MAIN_PAYMENT_RETURN_URL"),
			WebhookSecret: os.Getenv("MAIN_PAYMENT_WEBHOOK_SECRET"), Currency: envOr("MAIN_PAYMENT_CURRENCY", "RUB"),
		},
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func loadPostgres() (Postgres, error) {
	maxConns, err := envInt32("MAIN_POSTGRES_MAX_CONNS", 0)
	if err != nil {
		return Postgres{}, err
	}
	minConns, err := envInt32("MAIN_POSTGRES_MIN_CONNS", 0)
	if err != nil {
		return Postgres{}, err
	}
	maxLifetime, err := envDuration("MAIN_POSTGRES_MAX_CONN_LIFETIME", 0)
	if err != nil {
		return Postgres{}, err
	}
	maxIdle, err := envDuration("MAIN_POSTGRES_MAX_CONN_IDLE_TIME", 0)
	if err != nil {
		return Postgres{}, err
	}
	healthPeriod, err := envDuration("MAIN_POSTGRES_HEALTH_CHECK_PERIOD", 0)
	if err != nil {
		return Postgres{}, err
	}

	cfg := Postgres{
		DSN:               os.Getenv("MAIN_POSTGRES_DSN"),
		MaxConns:          maxConns,
		MinConns:          minConns,
		MaxConnLifetime:   maxLifetime,
		MaxConnIdleTime:   maxIdle,
		HealthCheckPeriod: healthPeriod,
	}
	if cfg.DSN == "" {
		port, err := envInt("MAIN_POSTGRES_PORT", defaultPGPort)
		if err != nil {
			return Postgres{}, err
		}
		host := envOr("MAIN_POSTGRES_HOST", defaultPGHost)
		db := envOr("MAIN_POSTGRES_DB", defaultPGDB)
		user := envOr("MAIN_POSTGRES_USER", defaultPGUser)
		pass := envOr("MAIN_POSTGRES_PASSWORD", defaultPGPass)
		cfg.DSN = fmt.Sprintf(
			"postgres://%s:%s@%s:%d/%s?sslmode=disable",
			url.QueryEscape(user), url.QueryEscape(pass), host, port, url.PathEscape(db),
		)
	}
	return cfg, nil
}

func loadRabbitMQ() (RabbitMQ, error) {
	cfg := RabbitMQ{
		URL:          os.Getenv("MAIN_RABBITMQ_URL"),
		Exchange:     envOr("MAIN_RABBITMQ_EXCHANGE", defaultExchange),
		ExchangeKind: envOr("MAIN_RABBITMQ_EXCHANGE_KIND", defaultExchangeKind),
	}
	heartbeat, err := envDuration("MAIN_RABBITMQ_HEARTBEAT", defaultHeartbeat)
	if err != nil {
		return RabbitMQ{}, err
	}
	cfg.Heartbeat = heartbeat

	if cfg.URL == "" {
		port, err := envInt("MAIN_RABBITMQ_AMQP_PORT", defaultRMQPort)
		if err != nil {
			return RabbitMQ{}, err
		}
		host := envOr("MAIN_RABBITMQ_HOST", defaultRMQHost)
		user := envOr("MAIN_RABBITMQ_USER", "guest")
		pass := envOr("MAIN_RABBITMQ_PASSWORD", "guest")
		cfg.URL = fmt.Sprintf(
			"amqp://%s:%s@%s:%d/",
			url.QueryEscape(user), url.QueryEscape(pass), host, port,
		)
	}
	return cfg, nil
}

func loadRelay() (Relay, error) {
	interval, err := envDuration("MAIN_RELAY_INTERVAL", defaultInterval)
	if err != nil {
		return Relay{}, err
	}
	batchSize, err := envInt("MAIN_RELAY_BATCH_SIZE", defaultBatchSize)
	if err != nil {
		return Relay{}, err
	}
	maxAttempts, err := envInt32("MAIN_RELAY_MAX_ATTEMPTS", defaultMaxAttempts)
	if err != nil {
		return Relay{}, err
	}
	baseBackoff, err := envDuration("MAIN_RELAY_BASE_BACKOFF", defaultBaseBackoff)
	if err != nil {
		return Relay{}, err
	}
	maxBackoff, err := envDuration("MAIN_RELAY_MAX_BACKOFF", defaultMaxBackoff)
	if err != nil {
		return Relay{}, err
	}
	publishTimeout, err := envDuration("MAIN_RELAY_PUBLISH_TIMEOUT", defaultPublishTimeout)
	if err != nil {
		return Relay{}, err
	}

	return Relay{
		Interval:       interval,
		BatchSize:      batchSize,
		MaxAttempts:    maxAttempts,
		BaseBackoff:    baseBackoff,
		MaxBackoff:     maxBackoff,
		PublishTimeout: publishTimeout,
	}, nil
}

func loadHTTP() (HTTP, error) {
	readHeader, err := envDuration("MAIN_HTTP_READ_HEADER_TIMEOUT", defaultHTTPReadHeaderTimeout)
	if err != nil {
		return HTTP{}, err
	}
	read, err := envDuration("MAIN_HTTP_READ_TIMEOUT", defaultHTTPReadTimeout)
	if err != nil {
		return HTTP{}, err
	}
	write, err := envDuration("MAIN_HTTP_WRITE_TIMEOUT", defaultHTTPWriteTimeout)
	if err != nil {
		return HTTP{}, err
	}
	idle, err := envDuration("MAIN_HTTP_IDLE_TIMEOUT", defaultHTTPIdleTimeout)
	if err != nil {
		return HTTP{}, err
	}
	shutdown, err := envDuration("MAIN_HTTP_SHUTDOWN_TIMEOUT", defaultHTTPShutdownTimeout)
	if err != nil {
		return HTTP{}, err
	}
	docsEnabled, err := envBool("MAIN_HTTP_DOCS_ENABLED", true)
	if err != nil {
		return HTTP{}, err
	}

	return HTTP{
		Addr:              envOr("MAIN_HTTP_ADDR", defaultHTTPAddr),
		ReadHeaderTimeout: readHeader,
		ReadTimeout:       read,
		WriteTimeout:      write,
		IdleTimeout:       idle,
		ShutdownTimeout:   shutdown,
		DocsEnabled:       docsEnabled,
	}, nil
}

func loadTracing() (Tracing, error) {
	insecure, err := envBool("OTEL_EXPORTER_OTLP_INSECURE", false)
	if err != nil {
		return Tracing{}, err
	}

	return Tracing{
		Endpoint:    strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		ServiceName: envOr("OTEL_SERVICE_NAME", defaultOTelServiceName),
		Sampler:     envOr("OTEL_TRACES_SAMPLER", defaultOTelSampler),
		SamplerArg:  envOr("OTEL_TRACES_SAMPLER_ARG", defaultOTelSamplerArg),
		Insecure:    insecure,
	}, nil
}

func (c Config) validate() error {
	if c.Postgres.DSN == "" {
		return fmt.Errorf("config: пустой MAIN_POSTGRES_DSN")
	}
	if c.RabbitMQ.URL == "" {
		return fmt.Errorf("config: пустой MAIN_RABBITMQ_URL")
	}
	if c.RabbitMQ.Exchange == "" {
		return fmt.Errorf("config: пустой MAIN_RABBITMQ_EXCHANGE")
	}
	if c.RabbitMQ.ExchangeKind != "topic" {
		return fmt.Errorf("config: MAIN_RABBITMQ_EXCHANGE_KIND неподдерживаемый тип exchange %q", c.RabbitMQ.ExchangeKind)
	}
	if c.RabbitMQ.Heartbeat <= 0 {
		return fmt.Errorf("config: MAIN_RABBITMQ_HEARTBEAT должен быть положительным")
	}
	if c.Relay.Interval <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_INTERVAL должен быть положительным")
	}
	if c.Relay.BatchSize <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_BATCH_SIZE должен быть положительным")
	}
	if c.Relay.MaxAttempts <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_MAX_ATTEMPTS должен быть положительным")
	}
	if c.Relay.BaseBackoff <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_BASE_BACKOFF должен быть положительным")
	}
	if c.Relay.MaxBackoff <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_MAX_BACKOFF должен быть положительным")
	}
	if c.Relay.MaxBackoff < c.Relay.BaseBackoff {
		return fmt.Errorf("config: MAIN_RELAY_MAX_BACKOFF должен быть не меньше MAIN_RELAY_BASE_BACKOFF")
	}
	if c.Relay.PublishTimeout <= 0 {
		return fmt.Errorf("config: MAIN_RELAY_PUBLISH_TIMEOUT должен быть положительным")
	}
	if c.HTTP.Addr == "" {
		return fmt.Errorf("config: пустой MAIN_HTTP_ADDR")
	}
	if c.HTTP.ReadHeaderTimeout <= 0 {
		return fmt.Errorf("config: MAIN_HTTP_READ_HEADER_TIMEOUT должен быть положительным")
	}
	if c.HTTP.ReadTimeout <= 0 {
		return fmt.Errorf("config: MAIN_HTTP_READ_TIMEOUT должен быть положительным")
	}
	if c.HTTP.WriteTimeout <= 0 {
		return fmt.Errorf("config: MAIN_HTTP_WRITE_TIMEOUT должен быть положительным")
	}
	if c.HTTP.IdleTimeout <= 0 {
		return fmt.Errorf("config: MAIN_HTTP_IDLE_TIMEOUT должен быть положительным")
	}
	if c.HTTP.ShutdownTimeout <= 0 {
		return fmt.Errorf("config: MAIN_HTTP_SHUTDOWN_TIMEOUT должен быть положительным")
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s=%q: %w", key, raw, err)
	}
	return v, nil
}

func envInt32(key string, fallback int32) (int32, error) {
	v, err := envInt(key, int(fallback))
	if err != nil {
		return 0, err
	}
	return int32(v), nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s=%q: %w", key, raw, err)
	}
	return v, nil
}

func envBool(key string, fallback bool) (bool, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("config: %s=%q: %w", key, raw, err)
	}
	return v, nil
}

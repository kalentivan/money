package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/config"
)

func setEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func TestLoad_FromParts(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN":       "",
		"MAIN_POSTGRES_HOST":      "db.local",
		"MAIN_POSTGRES_PORT":      "5544",
		"MAIN_POSTGRES_DB":        "tickets",
		"MAIN_POSTGRES_USER":      "user",
		"MAIN_POSTGRES_PASSWORD":  "pass",
		"MAIN_RABBITMQ_URL":       "",
		"MAIN_RABBITMQ_HOST":      "rmq.local",
		"MAIN_RABBITMQ_USER":      "rmquser",
		"MAIN_RABBITMQ_PASSWORD":  "rmqpass",
		"MAIN_RABBITMQ_AMQP_PORT": "5673",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t,
		"postgres://user:pass@db.local:5544/tickets?sslmode=disable",
		cfg.Postgres.DSN,
	)
	require.Equal(t,
		"amqp://rmquser:rmqpass@rmq.local:5673/",
		cfg.RabbitMQ.URL,
	)
	require.Equal(t, "ticketing", cfg.RabbitMQ.Exchange)
	require.Equal(t, "topic", cfg.RabbitMQ.ExchangeKind)
	require.Equal(t, 200*time.Millisecond, cfg.Relay.Interval)
	require.Equal(t, 100, cfg.Relay.BatchSize)
	require.Equal(t, int32(10), cfg.Relay.MaxAttempts)
	require.Equal(t, time.Second, cfg.Relay.BaseBackoff)
	require.Equal(t, time.Minute, cfg.Relay.MaxBackoff)
	require.Equal(t, 5*time.Second, cfg.Relay.PublishTimeout)
}

func TestLoad_ExplicitDSNAndRelayOverrides(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN":          "postgres://localhost/custom?sslmode=disable",
		"MAIN_POSTGRES_MAX_CONNS":    "12",
		"MAIN_RABBITMQ_URL":          "amqp://localhost:5672/",
		"MAIN_RABBITMQ_EXCHANGE":     "events",
		"MAIN_RELAY_INTERVAL":        "1s",
		"MAIN_RELAY_BATCH_SIZE":      "25",
		"MAIN_RELAY_MAX_ATTEMPTS":    "3",
		"MAIN_RELAY_BASE_BACKOFF":    "2s",
		"MAIN_RELAY_MAX_BACKOFF":     "30s",
		"MAIN_RELAY_PUBLISH_TIMEOUT": "7s",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "postgres://localhost/custom?sslmode=disable", cfg.Postgres.DSN)
	require.Equal(t, int32(12), cfg.Postgres.MaxConns)
	require.Equal(t, "events", cfg.RabbitMQ.Exchange)
	require.Equal(t, time.Second, cfg.Relay.Interval)
	require.Equal(t, 25, cfg.Relay.BatchSize)
	require.Equal(t, int32(3), cfg.Relay.MaxAttempts)
	require.Equal(t, 2*time.Second, cfg.Relay.BaseBackoff)
	require.Equal(t, 30*time.Second, cfg.Relay.MaxBackoff)
	require.Equal(t, 7*time.Second, cfg.Relay.PublishTimeout)
}

func TestLoad_InvalidValues(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		contains string
	}{
		{
			name: "invalid port",
			env: map[string]string{
				"MAIN_POSTGRES_DSN":  "",
				"MAIN_POSTGRES_PORT": "not-a-number",
			},
			contains: "MAIN_POSTGRES_PORT",
		},
		{
			name:     "invalid interval",
			env:      map[string]string{"MAIN_RELAY_INTERVAL": "10"},
			contains: "MAIN_RELAY_INTERVAL",
		},
		{
			name:     "zero batch size",
			env:      map[string]string{"MAIN_RELAY_BATCH_SIZE": "0"},
			contains: "MAIN_RELAY_BATCH_SIZE",
		},
		{
			name: "max backoff less than base",
			env: map[string]string{
				"MAIN_RELAY_BASE_BACKOFF": "5s",
				"MAIN_RELAY_MAX_BACKOFF":  "1s",
			},
			contains: "MAIN_RELAY_MAX_BACKOFF",
		},
		{
			name:     "unsupported exchange kind",
			env:      map[string]string{"MAIN_RABBITMQ_EXCHANGE_KIND": "fanout"},
			contains: "MAIN_RABBITMQ_EXCHANGE_KIND",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setEnv(t, map[string]string{
				"MAIN_POSTGRES_DSN": "postgres://localhost/main?sslmode=disable",
				"MAIN_RABBITMQ_URL": "amqp://localhost:5672/",
			})
			setEnv(t, tc.env)

			_, err := config.Load()
			require.ErrorContains(t, err, tc.contains)
		})
	}
}

func TestLoad_HTTPDefaults(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN": "postgres://localhost/main?sslmode=disable",
		"MAIN_RABBITMQ_URL": "amqp://localhost:5672/",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8080", cfg.HTTP.Addr)
	require.Equal(t, 5*time.Second, cfg.HTTP.ReadHeaderTimeout)
	require.Equal(t, 10*time.Second, cfg.HTTP.ReadTimeout)
	require.Equal(t, 30*time.Second, cfg.HTTP.WriteTimeout)
	require.Equal(t, time.Minute, cfg.HTTP.IdleTimeout)
	require.Equal(t, 10*time.Second, cfg.HTTP.ShutdownTimeout)
	require.True(t, cfg.HTTP.DocsEnabled)
}

func TestLoad_HTTPOverrides(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN":             "postgres://localhost/main?sslmode=disable",
		"MAIN_RABBITMQ_URL":             "amqp://localhost:5672/",
		"MAIN_HTTP_ADDR":                "127.0.0.1:9090",
		"MAIN_HTTP_READ_HEADER_TIMEOUT": "2s",
		"MAIN_HTTP_READ_TIMEOUT":        "3s",
		"MAIN_HTTP_WRITE_TIMEOUT":       "4s",
		"MAIN_HTTP_IDLE_TIMEOUT":        "5s",
		"MAIN_HTTP_SHUTDOWN_TIMEOUT":    "6s",
		"MAIN_HTTP_DOCS_ENABLED":        "false",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:9090", cfg.HTTP.Addr)
	require.Equal(t, 2*time.Second, cfg.HTTP.ReadHeaderTimeout)
	require.Equal(t, 3*time.Second, cfg.HTTP.ReadTimeout)
	require.Equal(t, 4*time.Second, cfg.HTTP.WriteTimeout)
	require.Equal(t, 5*time.Second, cfg.HTTP.IdleTimeout)
	require.Equal(t, 6*time.Second, cfg.HTTP.ShutdownTimeout)
	require.False(t, cfg.HTTP.DocsEnabled)
}

func TestLoad_InvalidHTTPValues(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		contains string
	}{
		{
			name:     "invalid docs flag",
			env:      map[string]string{"MAIN_HTTP_DOCS_ENABLED": "maybe"},
			contains: "MAIN_HTTP_DOCS_ENABLED",
		},
		{
			name:     "invalid read timeout",
			env:      map[string]string{"MAIN_HTTP_READ_TIMEOUT": "10"},
			contains: "MAIN_HTTP_READ_TIMEOUT",
		},
		{
			name:     "negative shutdown timeout",
			env:      map[string]string{"MAIN_HTTP_SHUTDOWN_TIMEOUT": "-1s"},
			contains: "MAIN_HTTP_SHUTDOWN_TIMEOUT",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setEnv(t, map[string]string{
				"MAIN_POSTGRES_DSN": "postgres://localhost/main?sslmode=disable",
				"MAIN_RABBITMQ_URL": "amqp://localhost:5672/",
			})
			setEnv(t, tc.env)

			_, err := config.Load()
			require.ErrorContains(t, err, tc.contains)
		})
	}
}

func TestLoad_TracingDefaults(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN": "postgres://localhost/main?sslmode=disable",
		"MAIN_RABBITMQ_URL": "amqp://localhost:5672/",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Empty(t, cfg.Tracing.Endpoint)
	require.Equal(t, "main", cfg.Tracing.ServiceName)
	require.Equal(t, "parentbased_always_on", cfg.Tracing.Sampler)
	require.Equal(t, "1", cfg.Tracing.SamplerArg)
	require.False(t, cfg.Tracing.Insecure)
}

func TestLoad_TracingOverrides(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN":           "postgres://localhost/main?sslmode=disable",
		"MAIN_RABBITMQ_URL":           "amqp://localhost:5672/",
		"OTEL_SERVICE_NAME":           "ticketing-main",
		"OTEL_EXPORTER_OTLP_ENDPOINT": " http://tempo:4317 ",
		"OTEL_EXPORTER_OTLP_INSECURE": "true",
		"OTEL_TRACES_SAMPLER":         "traceidratio",
		"OTEL_TRACES_SAMPLER_ARG":     "0.25",
	})

	cfg, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, "http://tempo:4317", cfg.Tracing.Endpoint)
	require.Equal(t, "ticketing-main", cfg.Tracing.ServiceName)
	require.Equal(t, "traceidratio", cfg.Tracing.Sampler)
	require.Equal(t, "0.25", cfg.Tracing.SamplerArg)
	require.True(t, cfg.Tracing.Insecure)
}

func TestLoad_InvalidTracingValues(t *testing.T) {
	setEnv(t, map[string]string{
		"MAIN_POSTGRES_DSN":           "postgres://localhost/main?sslmode=disable",
		"MAIN_RABBITMQ_URL":           "amqp://localhost:5672/",
		"OTEL_EXPORTER_OTLP_INSECURE": "maybe",
	})

	_, err := config.Load()
	require.ErrorContains(t, err, "OTEL_EXPORTER_OTLP_INSECURE")
}

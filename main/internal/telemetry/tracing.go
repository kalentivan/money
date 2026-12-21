// Package telemetry собирает TracerProvider основного сервиса.
package telemetry

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// Config содержит настройки трейсинга, пришедшие из конфигурации сервиса.
type Config struct {
	Endpoint    string
	ServiceName string
	Sampler     string
	SamplerArg  string
	Insecure    bool
}

// NewTracerProvider создаёт провайдер трейсов. При пустом Endpoint экспортер
// не создаётся — сервис работает без внешнего коллектора.
func NewTracerProvider(ctx context.Context, cfg Config) (*sdktrace.TracerProvider, error) {
	sampler, err := newSampler(cfg)
	if err != nil {
		return nil, err
	}

	serviceName := cfg.ServiceName
	if serviceName == "" {
		serviceName = "main"
	}

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithSampler(sampler),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceNameKey.String(serviceName),
			semconv.ServiceVersionKey.String("1.0.0"),
		)),
	}

	if endpoint := strings.TrimSpace(cfg.Endpoint); endpoint != "" {
		var clientOpts []otlptracegrpc.Option
		switch {
		case strings.HasPrefix(endpoint, "https://"):
			endpoint = strings.TrimPrefix(endpoint, "https://")
		case strings.HasPrefix(endpoint, "http://"):
			endpoint = strings.TrimPrefix(endpoint, "http://")
			clientOpts = append(clientOpts, otlptracegrpc.WithInsecure())
		case cfg.Insecure:
			clientOpts = append(clientOpts, otlptracegrpc.WithInsecure())
		}

		clientOpts = append(clientOpts, otlptracegrpc.WithEndpoint(endpoint))
		exporter, err := otlptrace.New(ctx, otlptracegrpc.NewClient(clientOpts...))
		if err != nil {
			return nil, fmt.Errorf("otel otlp exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exporter))
	}

	return sdktrace.NewTracerProvider(opts...), nil
}

func newSampler(cfg Config) (sdktrace.Sampler, error) {
	base := sdktrace.AlwaysSample()
	switch strings.ToLower(strings.TrimSpace(cfg.Sampler)) {
	case "", "always_on", "parentbased_always_on":
		return sdktrace.ParentBased(base), nil
	case "always_off", "parentbased_always_off":
		return sdktrace.ParentBased(sdktrace.NeverSample()), nil
	case "traceidratio", "parentbased_traceidratio":
		raw := cfg.SamplerArg
		if raw == "" {
			raw = "1"
		}
		ratio, err := strconv.ParseFloat(raw, 64)
		if err != nil || ratio < 0 || ratio > 1 {
			return nil, fmt.Errorf("telemetry: некорректный OTEL_TRACES_SAMPLER_ARG=%q", raw)
		}
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio)), nil
	default:
		return nil, fmt.Errorf("telemetry: неподдерживаемый OTEL_TRACES_SAMPLER=%q", cfg.Sampler)
	}
}

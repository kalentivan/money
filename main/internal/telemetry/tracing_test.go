package telemetry_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/telemetry"
)

func TestNewTracerProvider_NoExporter(t *testing.T) {
	for _, sampler := range []string{
		"",
		"always_on",
		"always_off",
		"parentbased_always_on",
		"parentbased_always_off",
		"traceidratio",
		"parentbased_traceidratio",
	} {
		t.Run(sampler, func(t *testing.T) {
			provider, err := telemetry.NewTracerProvider(context.Background(), telemetry.Config{
				ServiceName: "main",
				Sampler:     sampler,
				SamplerArg:  "0.5",
			})
			require.NoError(t, err)
			require.NotNil(t, provider)
			require.NoError(t, provider.Shutdown(context.Background()))
		})
	}
}

func TestNewTracerProvider_InvalidSampler(t *testing.T) {
	tests := []struct {
		name       string
		sampler    string
		samplerArg string
	}{
		{name: "unsupported sampler", sampler: "unknown"},
		{name: "non-numeric ratio", sampler: "traceidratio", samplerArg: "abc"},
		{name: "ratio out of range", sampler: "traceidratio", samplerArg: "1.5"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := telemetry.NewTracerProvider(context.Background(), telemetry.Config{
				ServiceName: "main",
				Sampler:     tc.sampler,
				SamplerArg:  tc.samplerArg,
			})
			require.Error(t, err)
			require.Nil(t, provider)
		})
	}
}

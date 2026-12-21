package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"

// NewTracer выбирает трейсер репозитория: переданный провайдер или глобальный,
// если конкретный провайдер не сконфигурирован.
func NewTracer(provider trace.TracerProvider) trace.Tracer {
	if provider == nil {
		return otel.Tracer(tracerName)
	}
	return provider.Tracer(tracerName)
}

// StartSpan открывает клиентский OpenTelemetry-спан для операции репозитория.
func StartSpan(
	ctx context.Context,
	tracer trace.Tracer,
	op string,
	attrs ...attribute.KeyValue,
) (context.Context, trace.Span) {
	baseAttrs := make([]attribute.KeyValue, 0, len(attrs)+1)
	baseAttrs = append(baseAttrs, attribute.String("db.system", "postgresql"))
	baseAttrs = append(baseAttrs, attrs...)

	return tracer.Start(
		ctx,
		op,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(baseAttrs...),
	)
}

// FinishSpan фиксирует ошибку в спане (если она есть) и завершает его.
func FinishSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// TxRollback откатывает транзакцию, игнорируя уже закрытую транзакцию после Commit.
func TxRollback(ctx context.Context, tx pgx.Tx) {
	if tx == nil {
		return
	}
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		trace.SpanFromContext(ctx).RecordError(err)
	}
}

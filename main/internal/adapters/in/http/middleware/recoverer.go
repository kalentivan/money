package middleware

import (
	"errors"
	"fmt"
	"net/http"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
)

// Recoverer превращает panic в Problem JSON вместо plain text chi Recoverer.
func Recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				err := fmt.Errorf("panic: %v", recovered)
				span := trace.SpanFromContext(r.Context())
				if span.SpanContext().IsValid() {
					span.RecordError(err)
					span.SetStatus(codes.Error, "panic")
				}
				mapper.WriteError(w, r, errors.New("internal server error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

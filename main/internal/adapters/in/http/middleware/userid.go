package middleware

import (
	"net/http"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/identity"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// UserID извлекает X-User-Id и кладёт его в контекст запроса.
// Проверка роли и принадлежности к объекту остаётся в usecases.
func UserID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get(identity.Header)
		parsed, err := uuid.Parse(raw)
		if err != nil {
			mapper.WriteError(w, r, mapper.ErrUnauthorized)
			return
		}
		ctx := identity.With(r.Context(), model.UserID(parsed))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

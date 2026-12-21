// Package identity хранит идентификатор пользователя, извлечённый из заголовка
// X-User-Id, в контексте запроса. Пакет не принимает решений о ролях — это
// обязанность usecases.
package identity

import (
	"context"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// Header — имя заголовка с идентификатором пользователя.
const Header = "X-User-Id"

type contextKey struct{}

// With возвращает контекст с идентификатором пользователя.
func With(ctx context.Context, id model.UserID) context.Context {
	return context.WithValue(ctx, contextKey{}, id)
}

// From возвращает идентификатор пользователя из контекста.
func From(ctx context.Context) (model.UserID, bool) {
	id, ok := ctx.Value(contextKey{}).(model.UserID)
	return id, ok
}

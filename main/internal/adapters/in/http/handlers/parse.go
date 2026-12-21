package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"uuid"

	"github.com/go-chi/chi/v5"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/identity"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

func userID(r *http.Request) (model.UserID, error) {
	id, ok := identity.From(r.Context())
	if !ok {
		return model.UserID{}, mapper.ErrUnauthorized
	}
	return id, nil
}

func uuidParam(r *http.Request, name string) (uuid.UUID, error) {
	raw := chi.URLParam(r, name)
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.UUID{}, mapper.ErrBadRequest
	}
	return id, nil
}

func uuidString(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, mapper.ErrBadRequest
	}
	return id, nil
}

// pagination разбирает query-параметры limit/offset афиши. Пустые значения
// заменяются на значения по умолчанию usecase, некорректные — на 400.
func pagination(r *http.Request) (limit, offset int, err error) {
	query := r.URL.Query()

	limit = event.DefaultAfishaLimit
	if raw := query.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > event.MaxAfishaLimit {
			return 0, 0, mapper.ErrBadRequest
		}
	}

	if raw := query.Get("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 {
			return 0, 0, mapper.ErrBadRequest
		}
	}

	return limit, offset, nil
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return mapper.ErrBadRequest
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return mapper.ErrBadRequest
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return mapper.ErrBadRequest
	}
	return nil
}

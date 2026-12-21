// Package response содержит helpers для JSON-ответов HTTP-адаптера.
package response

import (
	"encoding/json"
	"net/http"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
)

// JSON пишет JSON-ответ с заданным статусом.
func JSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

// Problem пишет JSON-представление ошибки.
func Problem(w http.ResponseWriter, problem dto.Problem) {
	JSON(w, problem.Status, problem)
}

// NoContent пишет ответ без тела.
func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

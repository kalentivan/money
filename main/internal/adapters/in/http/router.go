package inhttp

import (
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	generateddocs "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/docs"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/handlers"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/middleware"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/response"
)

// Dependencies содержит usecases, доступные HTTP-адаптеру.
type Dependencies struct {
	PaymentWebhook http.Handler
	Events         *handlers.Events
	Bookings       *handlers.Bookings
}

// NewRouter собирает chi-роутер с health-check и API v1.
func NewRouter(cfg Config, deps Dependencies) http.Handler {
	cfg = cfg.withDefaults()

	router := chi.NewRouter()
	router.Use(chimw.RequestID)
	router.Use(middleware.Route)
	router.Use(middleware.Recoverer)

	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		mapper.WriteError(w, r, mapper.ErrRouteNotFound)
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		mapper.WriteError(w, r, mapper.ErrMethodNotAllowed)
	})

	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	router.Get("/readyz", readiness(cfg))

	if deps.PaymentWebhook != nil {
		router.Post("/webhook/acquiremock", deps.PaymentWebhook.ServeHTTP)
	}

	router.Route("/api/v1", func(r chi.Router) {
		if cfg.DocsEnabled {
			r.Get("/docs/swagger.json", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, generateddocs.SwaggerInfo.ReadDoc())
			})
			r.Get("/docs/*", httpSwagger.Handler(
				httpSwagger.URL("/api/v1/docs/swagger.json"),
				httpSwagger.DeepLinking(true),
			))
		}

		r.Group(func(r chi.Router) {
			r.Use(middleware.UserID)

			r.Get("/events", deps.Events.Afisha)
			r.Post("/events", deps.Events.Create)
			r.Get("/events/{event_id}", deps.Events.Customer)
			r.Post("/events/{event_id}/cancel", deps.Events.Cancel)
			r.Get("/owner/events/{event_id}", deps.Events.Owner)

			if deps.Bookings.Account != nil {
				r.Get("/bookings", deps.Bookings.List)
			}
			r.Post("/bookings", deps.Bookings.Create)
			r.Post("/bookings/{booking_id}/pay", deps.Bookings.Pay)
			r.Post("/bookings/{booking_id}/cancel", deps.Bookings.Cancel)
			r.Post("/bookings/{booking_id}/refund", deps.Bookings.Refund)
			r.Post("/bookings/{booking_id}/promo", deps.Bookings.Promo)
		})
	})

	return router
}

func readiness(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cfg.HealthCheck == nil {
			response.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
			return
		}
		if err := cfg.HealthCheck(r.Context()); err != nil {
			slog.Warn("readiness check failed", slog.Any("error", err))
			mapper.WriteError(w, r, mapper.ErrNotReady)
			return
		}
		response.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	}
}

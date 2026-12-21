package inhttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// Server — HTTP-сервер с OpenTelemetry-инструментацией и graceful shutdown.
type Server struct {
	server *http.Server
	cfg    Config
}

// New создаёт сервер, оборачивая роутер в otelhttp.
func New(cfg Config, deps Dependencies) *Server {
	cfg = cfg.withDefaults()
	handler := otelhttp.NewHandler(NewRouter(cfg, deps), "main-http",
		otelhttp.WithFilter(shouldInstrument),
	)
	return &Server{
		cfg: cfg,
		server: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
			ReadTimeout:       cfg.ReadTimeout,
			WriteTimeout:      cfg.WriteTimeout,
			IdleTimeout:       cfg.IdleTimeout,
		},
	}
}

// Run запускает сервер и корректно завершает его при отмене ctx.
func (s *Server) Run(ctx context.Context) error {
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- s.server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http listen: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
		defer cancel()
		if err := s.server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("http shutdown: %w", err)
		}
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("http listen after shutdown: %w", err)
			}
		case <-shutdownCtx.Done():
			return shutdownCtx.Err()
		}
		return nil
	}
}

// Handler возвращает готовый handler (используется в httptest).
func (s *Server) Handler() http.Handler {
	return s.server.Handler
}

func shouldInstrument(r *http.Request) bool {
	path := r.URL.Path
	if path == "/healthz" || path == "/readyz" {
		return false
	}
	return !strings.HasPrefix(path, "/api/v1/docs")
}

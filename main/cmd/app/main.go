package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	httpadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
)

func main() {
	dsn := env("DATABASE_URL", "")
	secret := env("WEBHOOK_SECRET", "")
	if dsn == "" || secret == "" {
		log.Fatal("DATABASE_URL and WEBHOOK_SECRET are required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := waitForDatabase(db, 30*time.Second); err != nil {
		log.Fatal(err)
	}

	server := httpadapter.NewServer(db, httpadapter.Config{
		GatewayURL:       env("GATEWAY_URL", "http://payment-mock:8000"),
		PublicGatewayURL: env("PUBLIC_GATEWAY_URL", "http://localhost:8000"),
		PublicAppURL:     env("PUBLIC_APP_URL", "http://localhost:8080"),
		WebhookURL:       env("WEBHOOK_URL", "http://ticketing-main:8080/webhook"),
		WebhookSecret:    secret,
		DemoAuthEnabled:  envBool("DEMO_AUTH_ENABLED", false),
	})
	addr := env("ADDR", ":8080")
	httpServer := &http.Server{Addr: addr, Handler: server.Routes(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()
	log.Printf("ticketing API listening on %s", addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func waitForDatabase(db *sql.DB, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := db.PingContext(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("database did not become ready before timeout")
		case <-ticker.C:
		}
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		log.Fatalf("%s must be true or false", key)
	}
	return parsed
}

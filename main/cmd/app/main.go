package main

import (
	"context"
	"database/sql"
	"errors"
	_ "github.com/jackc/pgx/v5/stdlib"
	httpadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
	consumer "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/rmq"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/acquiremock"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	publisher "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/rmq"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/random"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/workers"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/integration"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, e := sql.Open("pgx", required("DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(30)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)
	store := postgres.New(db)
	if e = store.Migrate(ctx, env("MIGRATIONS_DIR", "../migrations/db")); e != nil {
		log.Fatal(e)
	}
	br := &postgres.Bookings{Store: store}
	er := &postgres.Events{Store: store}
	ur := &postgres.Users{Store: store}
	gateway := acquiremock.New(env("GATEWAY_URL", "http://payment-mock:8000"), env("PUBLIC_GATEWAY_URL", "http://localhost:8000"), env("PUBLIC_APP_URL", "http://localhost:8080"), env("WEBHOOK_URL", "http://ticketing-main:8080/webhook"), required("GATEWAY_API_TOKEN"))
	payments := &integration.Payments{Repo: store, Bookings: br, Gateway: gateway, Inbox: store}
	queries := &integration.Queries{Bookings: br, Events: er, Users: ur, Payments: store}
	deps := &httpadapter.Dependencies{Create: booking.NewCreateUseCase(br, er, ur), Pay: booking.NewPayUseCase(br, ur), Cancel: booking.NewCancelUseCase(br, ur), Refund: booking.NewRefundUseCase(br, ur, er), Promo: booking.NewApplyPromoCodeUseCase(br, ur, random.Generator{}), EventCreate: event.NewCreateUseCase(er, ur), EventCancel: event.NewCancelUseCase(er, br, ur), Queries: queries, Payments: payments, Auth: &integration.Auth{Users: ur, Sessions: store}, Health: store}
	handler := httpadapter.NewServer(deps, httpadapter.Config{PublicGatewayURL: gateway.PublicURL, PublicAppURL: gateway.AppURL, WebhookSecret: required("WEBHOOK_SECRET"), DemoAuthEnabled: envBool("DEMO_AUTH_ENABLED", false), TrustUserHeader: envBool("TRUST_USER_HEADER", false)})
	brokerURL := required("RABBITMQ_URL")
	relay := &publisher.Publisher{URL: brokerURL, Repo: store}
	consumers := &consumer.Consumer{URL: brokerURL, Payments: payments, Confirm: booking.NewConfirmPaymentUseCase(br, store), Refund: booking.NewConfirmRefundUseCase(br, store), EventCancellation: payments.CancelEventPayments, Notify: store.Notify}
	recovery := &workers.Recovery{Expiry: store, Repo: store, Payments: payments}
	var wg sync.WaitGroup
	for _, run := range []func(context.Context){relay.Run, recovery.Run, func(ctx context.Context) { consumers.Run(ctx, "ticketing.payments") }, func(ctx context.Context) { consumers.Run(ctx, "ticketing.confirmations") }, func(ctx context.Context) { consumers.Run(ctx, "ticketing.notifications") }} {
		wg.Add(1)
		go func(run func(context.Context)) { defer wg.Done(); run(ctx) }(run)
	}
	srv := &http.Server{Addr: env("ADDR", ":8080"), Handler: handler.Routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if e := srv.Shutdown(shutdown); e != nil {
			log.Printf("shutdown: %v", e)
		}
	}()
	log.Printf("ticketing listening on %s", srv.Addr)
	if e = srv.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
		log.Printf("HTTP server: %v", e)
	}
	stop()
	wg.Wait()
}
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s is required", key)
	}
	return v
}
func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, e := strconv.ParseBool(v)
	if e != nil {
		log.Fatalf("invalid %s", key)
	}
	return b
}

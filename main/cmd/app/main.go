package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"

	inhttp "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/handlers"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/acquiremock"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres/bookingrepo"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres/eventrepo"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres/userrepo"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/random"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/rmq"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/config"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/payment"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/telemetry"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("загрузка конфигурации: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug, //fixme вынести в переменные окружения
	})))

	if err := run(ctx, cfg); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("запуск сервиса: %v", err)
	}
}

func run(ctx context.Context, cfg config.Config) error {
	tracerProvider, err := telemetry.NewTracerProvider(ctx, telemetry.Config{
		Endpoint:    cfg.Tracing.Endpoint,
		ServiceName: cfg.Tracing.ServiceName,
		Sampler:     cfg.Tracing.Sampler,
		SamplerArg:  cfg.Tracing.SamplerArg,
		Insecure:    cfg.Tracing.Insecure,
	})
	if err != nil {
		return fmt.Errorf("tracer provider: %w", err)
	}
	otel.SetTracerProvider(tracerProvider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tracerProvider.Shutdown(shutdownCtx); err != nil {
			slog.Error("shutdown tracer provider", slog.Any("error", err))
		}
	}()

	pool, err := postgres.NewPool(ctx, postgres.Config{
		DSN:               cfg.Postgres.DSN,
		MaxConns:          cfg.Postgres.MaxConns,
		MinConns:          cfg.Postgres.MinConns,
		MaxConnLifetime:   cfg.Postgres.MaxConnLifetime,
		MaxConnIdleTime:   cfg.Postgres.MaxConnIdleTime,
		HealthCheckPeriod: cfg.Postgres.HealthCheckPeriod,
		TracerProvider:    tracerProvider,
	})
	if err != nil {
		return fmt.Errorf("postgres pool: %w", err)
	}
	defer pool.Close()

	ch, cleanup, err := newRabbitChannel(cfg.RabbitMQ)
	if err != nil {
		return err
	}
	defer cleanup()

	relay, err := rmq.NewRelay(pool, ch, rmq.Config{
		Exchange:       cfg.RabbitMQ.Exchange,
		Interval:       cfg.Relay.Interval,
		BatchSize:      cfg.Relay.BatchSize,
		MaxAttempts:    cfg.Relay.MaxAttempts,
		BaseBackoff:    cfg.Relay.BaseBackoff,
		MaxBackoff:     cfg.Relay.MaxBackoff,
		PublishTimeout: cfg.Relay.PublishTimeout,
	})
	if err != nil {
		return fmt.Errorf("outbox relay: %w", err)
	}

	httpServer, err := newHTTPServer(cfg, pool, tracerProvider)
	if err != nil {
		return err
	}

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return relay.Run(gctx) })
	g.Go(func() error { return httpServer.Run(gctx) })

	return g.Wait()
}

func newHTTPServer(
	cfg config.Config,
	pool *pgxpool.Pool,
	provider trace.TracerProvider,
) (*inhttp.Server, error) {
	eventRepo := eventrepo.New(pool, provider)
	bookingRepo := bookingrepo.New(pool, provider)
	userRepo := userrepo.New(pool, provider)
	refunder := booking.NewRefundUseCase(bookingRepo, userRepo, eventRepo)

	deps := inhttp.Dependencies{
		Events: &handlers.Events{
			Creator:      event.NewCreateUseCase(eventRepo, userRepo),
			AfishaLister: event.NewGetAfishaUseCase(eventRepo, userRepo),
			ForCustomer:  event.NewGetForCustomerUseCase(eventRepo, userRepo),
			ForOwner:     event.NewGetForOwnerUseCase(eventRepo, userRepo),
			Canceller:    event.NewCancelUseCase(eventRepo, bookingRepo, userRepo),
		},
		Bookings: &handlers.Bookings{
			Creator:      booking.NewCreateUseCase(bookingRepo, eventRepo, userRepo),
			Payer:        booking.NewPayUseCase(bookingRepo, userRepo),
			Canceller:    booking.NewCancelUseCase(bookingRepo, userRepo),
			Refunder:     refunder,
			PromoApplier: booking.NewApplyPromoCodeUseCase(bookingRepo, userRepo, random.Source{}),
			Account:      booking.NewAccount(bookingRepo, userRepo),
		},
	}

	if cfg.Payment.BaseURL != "" {
		gateway, err := acquiremock.New(acquiremock.Config{
			BaseURL: cfg.Payment.BaseURL, PublicURL: cfg.Payment.PublicURL,
			WebhookURL: cfg.Payment.WebhookURL, ReturnURL: cfg.Payment.ReturnURL,
		}, cfg.Payment.WebhookSecret)
		if err != nil {
			return nil, fmt.Errorf("acquiremock: %w", err)
		}
		invoiceRepo := &postgres.InvoiceRepository{DB: pool}
		invoices, err := payment.NewService(bookingRepo, invoiceRepo, gateway, cfg.Payment.Currency)
		if err != nil {
			return nil, err
		}
		deps.Bookings.Checkout = invoices
		deps.Bookings.RefundSimulated = true
		deps.Bookings.Refunder = booking.NewSimulatedRefund(refunder, invoiceRepo, booking.NewConfirmRefundUseCase(bookingRepo))
		deps.PaymentWebhook = inhttp.NewPaymentWebhook(gateway.ReadPaidWebhook, invoices, booking.NewConfirmPaymentUseCase(bookingRepo))
	}

	return inhttp.New(inhttp.Config{
		Addr:              cfg.HTTP.Addr,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
		ShutdownTimeout:   cfg.HTTP.ShutdownTimeout,
		DocsEnabled:       cfg.HTTP.DocsEnabled,
		HealthCheck:       pool.Ping,
	}, deps), nil
}

func newRabbitChannel(cfg config.RabbitMQ) (*amqp.Channel, func(), error) {
	conn, err := amqp.DialConfig(cfg.URL, amqp.Config{Heartbeat: cfg.Heartbeat})
	if err != nil {
		return nil, nil, fmt.Errorf("rabbitmq dial: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("rabbitmq channel: %w", err)
	}

	if err := ch.ExchangeDeclare(
		cfg.Exchange,
		cfg.ExchangeKind,
		true,  // durable
		false, // autoDelete
		false, // internal
		false, // noWait
		nil,
	); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("rabbitmq exchange declare %q: %w", cfg.Exchange, err)
	}

	cleanup := func() {
		_ = ch.Close()
		_ = conn.Close()
	}
	return ch, cleanup, nil
}

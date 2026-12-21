package rmq

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
	"uuid"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"

	pgadapter "gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/out/postgres"
)

type publishCall struct {
	exchange  string
	key       string
	mandatory bool
	immediate bool
	msg       amqp.Publishing
}

type fakePublisher struct {
	calls []publishCall
	err   error
}

func (p *fakePublisher) PublishWithContext(
	_ context.Context,
	exchange, key string,
	mandatory, immediate bool,
	msg amqp.Publishing,
) error {
	p.calls = append(p.calls, publishCall{
		exchange:  exchange,
		key:       key,
		mandatory: mandatory,
		immediate: immediate,
		msg:       msg,
	})
	return p.err
}

type markCall struct {
	id   int64
	when time.Time
}

type fakeStore struct {
	rows           []pgadapter.OutboxRow
	claimErr       error
	published      []markCall
	failed         []markCall
	markPublishErr error
	markFailedErr  error
	claimCalls     int
	onClaim        func()
}

func (s *fakeStore) ClaimOutboxBatch(_ context.Context, _ time.Time, _ int) ([]pgadapter.OutboxRow, error) {
	s.claimCalls++
	if s.onClaim != nil {
		s.onClaim()
	}
	return s.rows, s.claimErr
}

func (s *fakeStore) MarkOutboxPublished(_ context.Context, id int64, at time.Time) error {
	s.published = append(s.published, markCall{id: id, when: at})
	return s.markPublishErr
}

func (s *fakeStore) MarkOutboxFailed(_ context.Context, id int64, next time.Time) error {
	s.failed = append(s.failed, markCall{id: id, when: next})
	return s.markFailedErr
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testRow(id int64, attempts int32) pgadapter.OutboxRow {
	messageID := uuid.New()
	return pgadapter.OutboxRow{
		ID:          id,
		MessageID:   messageID,
		EventType:   "booking.created",
		Payload:     []byte(`{"booking_id":"b1"}`),
		CreatedAt:   time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC),
		AvailableAt: time.Date(2026, 8, 1, 10, 1, 0, 0, time.UTC),
		Attempts:    attempts,
	}
}

func testRelay(t *testing.T, store outboxStore, pub publisher, cfg Config) *Relay {
	t.Helper()
	cfg.Exchange = "ticketing"
	cfg.Logger = testLogger()
	now := time.Date(2026, 8, 1, 10, 2, 0, 0, time.UTC)
	relay, err := newRelay(store, pub, cfg, func() time.Time { return now })
	require.NoError(t, err)
	return relay
}

func TestNewRelay_InvalidArgs(t *testing.T) {
	store := &fakeStore{}
	pub := &fakePublisher{}

	_, err := newRelay(nil, pub, Config{Exchange: "ticketing"}, time.Now)
	require.ErrorContains(t, err, "outbox store")
	_, err = newRelay(store, nil, Config{Exchange: "ticketing"}, time.Now)
	require.ErrorContains(t, err, "publisher")
	_, err = newRelay(store, pub, Config{}, time.Now)
	require.ErrorContains(t, err, "exchange")
}

func TestRelay_Tick_PublishesAndMarks(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 2, 0, 0, time.UTC)
	first := testRow(1, 0)
	second := testRow(2, 0)
	second.EventType = "booking.pay.request"

	store := &fakeStore{rows: []pgadapter.OutboxRow{first, second}}
	pub := &fakePublisher{}
	relay := testRelay(t, store, pub, Config{})

	require.NoError(t, relay.tick(context.Background()))

	require.Len(t, pub.calls, 2)
	require.Equal(t, "ticketing", pub.calls[0].exchange)
	require.Equal(t, "booking.created", pub.calls[0].key)
	require.False(t, pub.calls[0].mandatory)
	require.False(t, pub.calls[0].immediate)
	require.Equal(t, first.MessageID.String(), pub.calls[0].msg.MessageId)
	require.Equal(t, "application/json", pub.calls[0].msg.ContentType)
	require.Equal(t, first.Payload, pub.calls[0].msg.Body)
	require.Equal(t, uint8(2), pub.calls[0].msg.DeliveryMode)
	require.Equal(t, first.CreatedAt, pub.calls[0].msg.Timestamp)
	require.Equal(t, "booking.pay.request", pub.calls[1].key)

	require.Equal(t, []markCall{{id: 1, when: now}, {id: 2, when: now}}, store.published)
	require.Empty(t, store.failed)
}

func TestRelay_Tick_PublishError_Backoff(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 2, 0, 0, time.UTC)
	row := testRow(7, 2)

	store := &fakeStore{rows: []pgadapter.OutboxRow{row}}
	pub := &fakePublisher{err: errors.New("broker unavailable")}
	relay := testRelay(t, store, pub, Config{BaseBackoff: time.Second, MaxBackoff: time.Minute})

	require.NoError(t, relay.tick(context.Background()))

	require.Len(t, pub.calls, 1)
	require.Empty(t, store.published)
	wantNext := pgadapter.NextOutboxAvailableAt(3, time.Second, time.Minute, now)
	require.Equal(t, []markCall{{id: 7, when: wantNext}}, store.failed)
}

func TestRelay_Tick_MaxAttempts(t *testing.T) {
	row := testRow(9, 9)

	store := &fakeStore{rows: []pgadapter.OutboxRow{row}}
	pub := &fakePublisher{err: errors.New("still failing")}
	relay := testRelay(t, store, pub, Config{
		MaxAttempts: 10,
		BaseBackoff: time.Second,
		MaxBackoff:  time.Minute,
	})

	require.NoError(t, relay.tick(context.Background()))
	require.Empty(t, store.published)
	require.Len(t, store.failed, 1)
}

func TestRelay_Tick_ClaimError(t *testing.T) {
	store := &fakeStore{claimErr: errors.New("db down")}
	relay := testRelay(t, store, &fakePublisher{}, Config{})

	err := relay.tick(context.Background())
	require.ErrorContains(t, err, "чтение outbox")
	require.Equal(t, 1, store.claimCalls)
}

func TestRelay_Tick_MarkErrors(t *testing.T) {
	t.Run("published", func(t *testing.T) {
		store := &fakeStore{
			rows:           []pgadapter.OutboxRow{testRow(1, 0)},
			markPublishErr: errors.New("update failed"),
		}
		relay := testRelay(t, store, &fakePublisher{}, Config{})
		err := relay.tick(context.Background())
		require.ErrorContains(t, err, "отметка публикации")
	})

	t.Run("failed", func(t *testing.T) {
		store := &fakeStore{
			rows:          []pgadapter.OutboxRow{testRow(2, 0)},
			markFailedErr: errors.New("update failed"),
		}
		pub := &fakePublisher{err: errors.New("publish failed")}
		relay := testRelay(t, store, pub, Config{})
		err := relay.tick(context.Background())
		require.ErrorContains(t, err, "отметка неудачной публикации")
	})
}

func TestRelay_Run_ContextCanceled(t *testing.T) {
	store := &fakeStore{}
	relay := testRelay(t, store, &fakePublisher{}, Config{Interval: time.Hour})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, relay.Run(ctx))
	require.Zero(t, store.claimCalls)
}

func TestRelay_Run_StopsAfterTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := &fakeStore{onClaim: cancel}
	relay := testRelay(t, store, &fakePublisher{}, Config{Interval: time.Hour})

	require.NoError(t, relay.Run(ctx))
	require.Equal(t, 1, store.claimCalls)
}

func TestRelay_Tick_ContextCanceledSkipsPublish(t *testing.T) {
	store := &fakeStore{rows: []pgadapter.OutboxRow{testRow(1, 0)}}
	pub := &fakePublisher{}
	relay := testRelay(t, store, pub, Config{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, relay.tick(ctx))
	require.Empty(t, pub.calls)
	require.Empty(t, store.published)
}

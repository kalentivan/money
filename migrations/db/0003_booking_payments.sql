-- Tracks the external AcquireMock invoice associated with a real ticket order.
-- The partial unique index prevents concurrent active invoices per booking.
ALTER TABLE event_seats
    ADD COLUMN reserved_order_id UUID REFERENCES orders(id);

-- A booking can contain multiple INTEGER-priced seats; their sum is int64 in
-- the domain and must not overflow the database order total.
ALTER TABLE orders
    ALTER COLUMN total TYPE BIGINT;

CREATE INDEX event_seats_reserved_order_idx
    ON event_seats(reserved_order_id)
    WHERE reserved_order_id IS NOT NULL;

CREATE TABLE booking_payments (
    id UUID PRIMARY KEY,
    booking_id UUID NOT NULL REFERENCES orders(id),
    gateway_payment_id UUID UNIQUE,
    amount BIGINT NOT NULL CHECK (amount > 0),
    status TEXT NOT NULL CHECK (status IN (
        'creating', 'pending', 'paid', 'late_paid', 'failed'
    )),
    checkout_url TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX booking_payments_one_active_per_booking
    ON booking_payments(booking_id)
    WHERE status IN ('creating', 'pending');

CREATE INDEX booking_payments_booking_idx
    ON booking_payments(booking_id, created_at DESC);

-- Additive migration. Existing orders, payments, inbox and outbox are retained.
ALTER TABLE orders ADD COLUMN IF NOT EXISTS promo_code TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS discount_percent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS refund_requested BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE booking_payments ADD COLUMN IF NOT EXISTS gateway_refund_id TEXT;
ALTER TABLE booking_payments ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT 'RUB';
ALTER TABLE booking_payments DROP CONSTRAINT IF EXISTS booking_payments_status_check;
ALTER TABLE booking_payments ADD CONSTRAINT booking_payments_status_check CHECK
 (status IN ('creating','pending','paid','late_paid','failed','refunding','refunded'));
-- Retain ownership on sold seats, including records from the previous adapter.
UPDATE event_seats s SET reserved_order_id=o.id FROM order_items i JOIN orders o ON o.id=i.order_id
 WHERE i.seat_id=s.id AND s.status='occupy' AND o.status='paid' AND s.reserved_order_id IS NULL;
CREATE TABLE IF NOT EXISTS sessions (
 token_hash TEXT PRIMARY KEY, user_id UUID NOT NULL REFERENCES users(id), expires_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE IF NOT EXISTS notifications (
 message_id UUID PRIMARY KEY, message_type TEXT NOT NULL, payload JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Prevent two live tickets for the same seat while allowing resale after refund.
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS seat_id UUID REFERENCES event_seats(id);
UPDATE tickets t SET seat_id=i.seat_id FROM order_items i WHERE t.order_item_id=i.id AND t.seat_id IS NULL;
ALTER TABLE tickets ALTER COLUMN seat_id SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS tickets_one_live_per_seat ON tickets(seat_id) WHERE status IN ('valid','used');

-- Previous adapter recorded late charges without compensation. Re-enqueue them once
-- under the migration ledger; the confirmation use case decides whether to refund.
INSERT INTO outbox(message_id,message_type,payload)
 SELECT gen_random_uuid(),'payment.acquired',jsonb_build_object(
 'payment_id',p.gateway_payment_id,'booking_id',p.booking_id,'amount',p.amount,'currency',p.currency,'status','paid')
 FROM booking_payments p JOIN orders o ON o.id=p.booking_id
 WHERE p.status IN ('late_paid','paid') AND o.status NOT IN ('paid','refunded') AND p.gateway_payment_id IS NOT NULL;

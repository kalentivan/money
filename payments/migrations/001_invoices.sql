-- Apply to the application's existing database. Existing application tables
-- and historical payment tables are not changed or removed.
CREATE TABLE IF NOT EXISTS payment_invoices (
    booking_id UUID PRIMARY KEY REFERENCES orders(id),
    payment_id UUID UNIQUE,
    amount BIGINT NOT NULL CHECK (amount > 0),
    currency TEXT NOT NULL CHECK (currency <> ''),
    page_url TEXT,
    CHECK ((payment_id IS NULL AND page_url IS NULL) OR
           (payment_id IS NOT NULL AND page_url IS NOT NULL))
);

ALTER TABLE orders
    ADD COLUMN promo_code TEXT NOT NULL DEFAULT '',
    ADD COLUMN discount_percent INT NOT NULL DEFAULT 0
        CHECK (discount_percent >= 0 AND discount_percent <= 100);

CREATE TABLE IF NOT EXISTS payment_invoices (
    booking_id UUID PRIMARY KEY REFERENCES orders(id),
    payment_id UUID UNIQUE,
    amount     BIGINT NOT NULL CHECK (amount > 0),
    currency   TEXT NOT NULL CHECK (currency <> ''),
    page_url   TEXT,
    CHECK ((payment_id IS NULL AND page_url IS NULL) OR
           (payment_id IS NOT NULL AND page_url IS NOT NULL))
);

-- Reserve locks the order row before inserting. A concurrent price update
-- must see that reservation before it can commit a different total.
CREATE FUNCTION keep_invoiced_order_total() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.total <> NEW.total AND EXISTS (
        SELECT 1 FROM payment_invoices WHERE booking_id = OLD.id
    ) THEN
        RAISE EXCEPTION 'order total is fixed while an invoice exists' USING ERRCODE = '23514', CONSTRAINT = 'invoiced_order_total';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER orders_keep_invoiced_total BEFORE UPDATE OF total ON orders
FOR EACH ROW EXECUTE FUNCTION keep_invoiced_order_total();

DROP TRIGGER IF EXISTS orders_keep_invoiced_total ON orders;
DROP FUNCTION IF EXISTS keep_invoiced_order_total();
DROP TABLE IF EXISTS payment_invoices;

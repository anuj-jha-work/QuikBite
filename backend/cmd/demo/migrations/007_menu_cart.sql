ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_total_check;
ALTER TABLE orders ADD CONSTRAINT orders_total_check CHECK (total BETWEEN quantity * 100 AND quantity * 350);
ALTER TABLE orders ADD COLUMN cart_key text NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN menu_summary text NOT NULL DEFAULT 'Tandoori paneer bowl';

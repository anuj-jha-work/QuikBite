-- Serialize cutover with existing checkout and inventory transactions.
SELECT id FROM inventory WHERE id=1 FOR UPDATE;

CREATE TABLE dish_inventory (
    dish_id text PRIMARY KEY CHECK (dish_id IN ('paneer','biryani','chole','roll')),
    available integer NOT NULL CHECK (available >= 0),
    reserved integer NOT NULL CHECK (reserved >= 0),
    consumed integer NOT NULL CHECK (consumed >= 0),
    wasted integer NOT NULL CHECK (wasted >= 0)
);
CREATE TABLE order_dishes (
    order_id bigint NOT NULL REFERENCES orders(id),
    dish_id text NOT NULL REFERENCES dish_inventory(dish_id),
    quantity integer NOT NULL CHECK (quantity BETWEEN 1 AND 10),
    PRIMARY KEY (order_id,dish_id)
);
CREATE TABLE dish_stock_movements (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_key text NOT NULL UNIQUE,
    dish_id text NOT NULL REFERENCES dish_inventory(dish_id),
    order_id bigint REFERENCES orders(id),
    kind text NOT NULL CHECK (kind IN ('opening','reserve','release','consume','restock','waste')),
    available_delta integer NOT NULL, reserved_delta integer NOT NULL,
    consumed_delta integer NOT NULL, wasted_delta integer NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now()
);

-- Existing shared stock belongs to the original paneer bowl. The three
-- additional dishes get five synthetic portions each as an explicit restock.
INSERT INTO dish_inventory (dish_id,available,reserved,consumed,wasted)
SELECT 'paneer',available,0,0,wasted FROM inventory WHERE id=1
UNION ALL SELECT 'biryani',5,0,0,0
UNION ALL SELECT 'chole',5,0,0,0
UNION ALL SELECT 'roll',5,0,0,0;

-- Historical cart keys encode validated dish, spice and quantity. Group
-- different spice variants of one dish into one stock reservation.
INSERT INTO order_dishes(order_id,dish_id,quantity)
SELECT id,'paneer',quantity FROM orders WHERE cart_key=''
UNION ALL
SELECT o.id,split_part(part,':',1),sum(split_part(part,':',3)::integer)::integer
FROM orders o CROSS JOIN LATERAL unnest(string_to_array(o.cart_key,'|')) AS p(part)
WHERE o.cart_key<>'' GROUP BY o.id,split_part(part,':',1);

UPDATE dish_inventory d SET reserved=m.reserved,consumed=m.consumed
FROM (
    SELECT od.dish_id,
        COALESCE(sum(od.quantity) FILTER (WHERE o.status='Confirmed'),0)::integer AS reserved,
        COALESCE(sum(od.quantity) FILTER (WHERE o.status NOT IN ('Confirmed','Cancelled')),0)::integer AS consumed
    FROM order_dishes od JOIN orders o ON o.id=od.order_id GROUP BY od.dish_id
) m WHERE d.dish_id=m.dish_id;

-- Abort instead of silently losing any historical reservations or consumption.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM orders o LEFT JOIN order_dishes d ON d.order_id=o.id GROUP BY o.id,o.quantity HAVING COALESCE(sum(d.quantity),0)<>o.quantity)
       OR EXISTS (SELECT 1 FROM inventory i CROSS JOIN (SELECT sum(reserved) r,sum(consumed) c FROM dish_inventory) d WHERE i.reserved<>d.r OR i.consumed<>d.c) THEN
        RAISE EXCEPTION 'Dish inventory migration cannot reconcile historical orders';
    END IF;
END $$;

INSERT INTO dish_stock_movements(request_key,dish_id,kind,available_delta,reserved_delta,consumed_delta,wasted_delta)
SELECT 'opening:'||dish_id,dish_id,'opening',available,reserved,consumed,wasted FROM dish_inventory;
UPDATE inventory SET available=available+15 WHERE id=1;
INSERT INTO stock_movements(request_key,kind,available_delta,reserved_delta,consumed_delta,wasted_delta)
VALUES ('dish-inventory-opening','restock',15,0,0,0);

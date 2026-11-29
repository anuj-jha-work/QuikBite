ALTER TABLE inventory ADD COLUMN wasted integer NOT NULL DEFAULT 0 CHECK(wasted>=0);
CREATE TABLE stock_movements (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 request_key text NOT NULL UNIQUE,
 order_id bigint REFERENCES orders(id),
 kind text NOT NULL CHECK(kind IN ('opening','reserve','release','consume','restock','waste')),
 available_delta integer NOT NULL, reserved_delta integer NOT NULL, consumed_delta integer NOT NULL, wasted_delta integer NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO stock_movements(request_key,kind,available_delta,reserved_delta,consumed_delta,wasted_delta)
SELECT 'opening','opening',available,reserved,consumed,wasted FROM inventory WHERE id=1;
CREATE TABLE future_orders (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 request_key text NOT NULL UNIQUE,
 kind text NOT NULL CHECK(kind IN ('scheduled','recurring','group')),
 quantity integer NOT NULL CHECK(quantity BETWEEN 1 AND 10),
 due_at timestamptz NOT NULL,
 state text NOT NULL DEFAULT 'Pending' CHECK(state IN ('Pending','Released','Unavailable','Cancelled')),
 order_id bigint UNIQUE REFERENCES orders(id),
 reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX due_future_orders ON future_orders(due_at,id) WHERE state='Pending';
CREATE TABLE group_orders (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 request_key text NOT NULL UNIQUE,
 cutoff_at timestamptz NOT NULL,
 state text NOT NULL DEFAULT 'Open' CHECK(state IN ('Open','Closing','Finalized','Unavailable','Cancelled')),
 order_id bigint UNIQUE REFERENCES orders(id)
);
CREATE TABLE group_participants (
 group_id bigint NOT NULL REFERENCES group_orders(id),
 participant text NOT NULL CHECK(length(participant) BETWEEN 1 AND 40),
 quantity integer NOT NULL CHECK(quantity BETWEEN 1 AND 10),
 PRIMARY KEY(group_id,participant)
);
CREATE TABLE recurring_rules (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 request_key text NOT NULL UNIQUE,
 quantity integer NOT NULL CHECK(quantity BETWEEN 1 AND 10),
 interval_minutes integer NOT NULL CHECK(interval_minutes IN (1440,10080)),
 next_at timestamptz NOT NULL,
 active boolean NOT NULL DEFAULT true
);

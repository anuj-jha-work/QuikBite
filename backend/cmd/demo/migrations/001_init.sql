CREATE TABLE IF NOT EXISTS inventory (
    id integer PRIMARY KEY CHECK (id = 1),
    available integer NOT NULL CHECK (available >= 0),
    reserved integer NOT NULL CHECK (reserved >= 0),
    consumed integer NOT NULL CHECK (consumed >= 0)
);
CREATE TABLE IF NOT EXISTS orders (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_key text NOT NULL UNIQUE CHECK (length(request_key) BETWEEN 1 AND 100),
    quantity integer NOT NULL CHECK (quantity BETWEEN 1 AND 10),
    total integer NOT NULL CHECK (total = quantity * 249),
    status text NOT NULL CHECK (status IN ('Confirmed','Preparing','Ready','Delivered','Cancelled')),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS order_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id bigint NOT NULL REFERENCES orders(id),
    status text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now()
);

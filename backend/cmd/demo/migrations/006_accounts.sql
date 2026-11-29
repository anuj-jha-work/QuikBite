CREATE TABLE app_users (
 id text PRIMARY KEY,
 email text NOT NULL,
 display_name text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE app_sessions (
 token_hash text PRIMARY KEY,
 user_id text NOT NULL REFERENCES app_users(id),
 expires_at timestamptz NOT NULL
);
CREATE INDEX app_sessions_expiry ON app_sessions(expires_at);
ALTER TABLE orders ADD COLUMN owner_id text REFERENCES app_users(id);
ALTER TABLE future_orders ADD COLUMN owner_id text REFERENCES app_users(id);
ALTER TABLE group_orders ADD COLUMN owner_id text REFERENCES app_users(id);
ALTER TABLE recurring_rules ADD COLUMN owner_id text REFERENCES app_users(id);
CREATE INDEX orders_owner ON orders(owner_id,id);
CREATE INDEX future_orders_owner ON future_orders(owner_id,id);
CREATE INDEX group_orders_owner ON group_orders(owner_id,id);
CREATE INDEX recurring_rules_owner ON recurring_rules(owner_id,id);

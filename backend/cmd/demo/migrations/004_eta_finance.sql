CREATE TABLE eta_estimates (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id bigint NOT NULL REFERENCES orders(id),
    state text NOT NULL,
    generated_at timestamptz NOT NULL DEFAULT now(),
    central_at timestamptz NOT NULL,
    lower_at timestamptz NOT NULL,
    upper_at timestamptz NOT NULL,
    explanation text NOT NULL,
    CHECK(lower_at <= central_at AND central_at <= upper_at)
);
CREATE INDEX eta_order_history ON eta_estimates(order_id,id DESC);
CREATE TABLE provider_events (
    id text PRIMARY KEY,
    order_id bigint NOT NULL REFERENCES orders(id),
    kind text NOT NULL CHECK(kind IN ('capture','refund')),
    amount_minor bigint NOT NULL CHECK(amount_minor > 0),
    received_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE ledger_entries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id text NOT NULL REFERENCES provider_events(id),
    account text NOT NULL CHECK(account IN ('provider_cash','customer_payments')),
    signed_minor bigint NOT NULL CHECK(signed_minor <> 0),
    posted_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(event_id,account)
);
-- Existing demo data was explicitly synthetic and confirmed with simulated payment.
INSERT INTO provider_events(id,order_id,kind,amount_minor)
SELECT 'capture:'||id,id,'capture',total::bigint*100 FROM orders;
INSERT INTO provider_events(id,order_id,kind,amount_minor)
SELECT 'cancel:'||id,id,'refund',total::bigint*100 FROM orders WHERE status='Cancelled';
INSERT INTO ledger_entries(event_id,account,signed_minor)
SELECT id,'provider_cash',CASE WHEN kind='capture' THEN amount_minor ELSE -amount_minor END FROM provider_events
UNION ALL SELECT id,'customer_payments',CASE WHEN kind='capture' THEN -amount_minor ELSE amount_minor END FROM provider_events;

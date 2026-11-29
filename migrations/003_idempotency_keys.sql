CREATE TABLE idempotency_keys (
    idempotency_key VARCHAR(255) PRIMARY KEY CHECK (length(idempotency_key) > 0),
    request_hash    TEXT NOT NULL,
    transaction_id  UUID REFERENCES transactions (id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
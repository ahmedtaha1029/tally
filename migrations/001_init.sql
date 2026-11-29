CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(255) NOT NULL,
    currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (id, currency)
);

CREATE TABLE transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    description VARCHAR(255) NOT NULL DEFAULT '',
    currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (id, currency)
);

CREATE TABLE entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id UUID NOT NULL,
    account_id UUID NOT NULL,
    direction VARCHAR(10) NOT NULL CHECK (direction IN ('credit', 'debit')),
    amount BIGINT NOT NULL CHECK (amount > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    currency VARCHAR(3) NOT NULL,
    FOREIGN KEY (transaction_id, currency) REFERENCES transactions (id, currency),
    FOREIGN KEY (account_id, currency) REFERENCES accounts (id, currency)
);

CREATE INDEX entries_account_id_idx ON entries(account_id);
CREATE INDEX entries_transaction_id_idx ON entries(transaction_id);

CREATE FUNCTION prevent_entry_changes()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'Entries cannot be changed or deleted.';
END;
$$;

CREATE TRIGGER prevent_entry_updates_and_deletes
BEFORE UPDATE OR DELETE ON entries
FOR EACH ROW
EXECUTE FUNCTION prevent_entry_changes();

CREATE TRIGGER prevent_entry_truncate
BEFORE TRUNCATE ON entries
FOR EACH STATEMENT
EXECUTE FUNCTION prevent_entry_changes();

# Tally

A small double-entry ledger service written in Go. It exposes a JSON HTTP API for creating accounts, posting balanced transactions and reading balances, backed by PostgreSQL.

I built Tally to learn Go by working on a problem where correctness matters: money. It is a learning project, not production software.

## Features

- **Double-entry bookkeeping:** every transaction needs at least two entries, and total debits must equal total credits.
- **Money as integers:** amounts are stored as `BIGINT` minor units (cents), never floats.
- **Immutable entries:** database triggers reject any `UPDATE`, `DELETE` or `TRUNCATE` on the `entries` table.
- **Idempotent writes:** `POST /transactions` requires an `Idempotency-Key` header, so retries never double-post.
- **Overdraft protection:** accounts reject transactions that would take them below zero unless created with `allow_negative`.
- **Concurrency-safe:** accounts are locked with `SELECT ... FOR UPDATE` in a fixed order, so concurrent transfers can't double-spend or deadlock.
- **Currency safety:** a transaction and all its accounts must share the same currency, enforced by composite foreign keys in the schema.
- **Operational basics:** structured logging with `log/slog`, a request ID on every response, graceful shutdown, versioned SQL migrations that run on startup.

## Architecture

```
HTTP request
    │
    ▼
RequestLogger middleware   request ID + one log line per request
    │
    ▼
internal/api               routing, JSON decoding, input validation, error → status mapping
    │
    ▼
internal/ledger            pure domain rules (no database, no JSON): Transaction.Validate()
    │
    ▼
internal/store             SQL, DB transactions, row locking, idempotency
    │
    ▼
PostgreSQL                 constraints + triggers as a last line of defence
```

```
cmd/ledgerd/          entry point: config, DB connection, migrations, HTTP server
internal/api/         handlers and middleware (net/http, Go 1.22+ routing patterns)
internal/ledger/      domain types and double-entry validation
internal/store/       PostgreSQL storage layer (database/sql + pgx)
internal/db/          connection with retry/backoff, goose migration runner
internal/config/      environment-based configuration
migrations/           goose SQL migrations (embedded into the binary)
```

The API layer depends on a small `Store` interface, so handlers can be tested without a database. The `ledger` package knows nothing about HTTP or SQL.

## API

All amounts are integers in minor units (for example `1000` = 10.00 USD). An account's balance is **credits minus debits**.

| Method | Path | Description |
|---|---|---|
| `POST` | `/accounts` | Create an account |
| `POST` | `/transactions` | Post a balanced transaction (requires `Idempotency-Key` header) |
| `GET` | `/accounts/{id}/balance` | Get an account's balance |

### Status codes

| Code | Meaning |
|---|---|
| `201` | Created (including an idempotent replay, which also sets `Idempotent-Replayed: true`) |
| `400` | Invalid input: bad JSON, unbalanced transaction, invalid amount or direction, unknown account or currency mismatch |
| `404` | Account not found |
| `413` | Request body larger than 1 MiB |
| `422` | Insufficient funds, or an `Idempotency-Key` reused with a different request |
| `500` | Internal error (details are logged, never returned to the client) |

### Example

```bash
# 1. A funding account that may go negative, and a customer account that may not
curl -s -X POST localhost:8080/accounts \
  -d '{"name":"funding","currency":"USD","allow_negative":true}'
# {"id":"<FUNDING_ID>"}

curl -s -X POST localhost:8080/accounts \
  -d '{"name":"alice","currency":"USD"}'
# {"id":"<ALICE_ID>"}

# 2. Deposit 100.00 USD: debit funding, credit alice
curl -s -X POST localhost:8080/transactions \
  -H 'Idempotency-Key: deposit-001' \
  -d '{
        "description": "initial deposit",
        "currency": "USD",
        "entries": [
          {"account_id": "<FUNDING_ID>", "direction": "debit",  "amount": 10000},
          {"account_id": "<ALICE_ID>",   "direction": "credit", "amount": 10000}
        ]
      }'
# {"id":"<TRANSACTION_ID>"}

# 3. Retrying the exact same request returns the same transaction and posts nothing new
#    (response header: Idempotent-Replayed: true)

# 4. Check the balance
curl -s localhost:8080/accounts/<ALICE_ID>/balance
# {"account_id":"<ALICE_ID>","balance":10000}
```

## Design decisions

**Integer minor units instead of floats.** Floating-point arithmetic can't represent most decimal amounts exactly, so sums drift. Amounts are `int64` in Go and `BIGINT` in Postgres, always positive. The `direction` field (`debit` or `credit`) carries the sign.

**Immutable entries.** Once written, ledger entries never change. Triggers on the `entries` table raise an exception on update, delete or truncate, so even a buggy query or a manual mistake can't rewrite history. Corrections should be made by posting new transactions.

**Idempotency keys claimed first.** Inside the same DB transaction that writes the ledger rows, `POST /transactions` first does `INSERT ... ON CONFLICT DO NOTHING` on the key. A second request with the same key waits for the first to commit or roll back, then either replays the stored result or is rejected. The request is fingerprinted with SHA-256, so reusing a key for a *different* request is an error (`422`) and not a silent replay. If the first attempt fails (for example insufficient funds), the whole transaction rolls back and the key is not consumed.

**Row locks in a fixed order.** To check for overdrafts safely, the store locks every touched account with `SELECT ... FOR UPDATE` before reading balances. Locks are taken in sorted account-ID order so two opposite transfers (A to B and B to A) can't deadlock.

**Defence in depth.** Validation happens in the API layer (formats and sizes), in the domain layer (double-entry rules) and again in the database (CHECK constraints, foreign keys including currency, triggers). Each layer assumes the others might have a bug.

**Domain logic separated from HTTP and SQL.** `ledger.Transaction.Validate()` is a pure function with sentinel errors that callers check with `errors.Is`, which keeps it simple to unit test and keeps JSON and SQL out of the domain package.

**Balances are computed from entries.** The balance is a `SUM` over an account's entries, so it can never disagree with the ledger. The trade-off is that it gets slower as history grows (see Roadmap).

## Running it

### Requirements

- Go (the version in `go.mod`)
- Docker, for the PostgreSQL container (or any Postgres instance you already have)

### Setup

```bash
cp .env.example .env      # then fill in DB_HOST, DB_PORT, DB_USER, DB_PASSWORD, DB_NAME

# Start PostgreSQL only
docker compose up -d pgsql

# Run the API (applies migrations automatically on startup)
go run ./cmd/ledgerd
```

For a local Postgres from the compose file, use `DB_HOST=localhost` and any free port for `DB_PORT` (compose maps it to the container's 5432).

### Configuration

| Variable | Default | Description |
|---|---|---|
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME` | | PostgreSQL connection settings |
| `PORT` | `8080` | HTTP listen port |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | text | Set to `json` for JSON logs |

## Tests

```bash
go test ./...          # database tests are skipped automatically if Postgres isn't reachable
go test -race ./...    # recommended: runs the concurrency tests under the race detector
```

The store tests run against a real PostgreSQL database and cover, among other things:

- valid and unbalanced transactions, missing accounts and currency mismatches (with rollback),
- insufficient funds and a **concurrent double-spend** test,
- idempotent replay, key reuse with a different request, failure not consuming a key, and **concurrent requests with the same key**.

The API and ledger packages have their own unit tests.

## Roadmap

Ideas I would like to explore next:

- [ ] Docker image for the API (the compose file already has an `api` service waiting for a `Dockerfile`)
- [ ] CI with GitHub Actions and a Postgres service container
- [ ] Reversals (contra-transactions that reference the original)
- [ ] `GET /accounts/{id}/entries` with cursor pagination (statements)
- [ ] Balance snapshots or a cached balance, so reads don't scan all entries
- [ ] Holds / authorizations (pending, then posted or voided)
- [ ] Authentication (API keys or JWT) and an OpenAPI spec
- [ ] Health/readiness endpoints and metrics
- [ ] A small React dashboard on top of the API
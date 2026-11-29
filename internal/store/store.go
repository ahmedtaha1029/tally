package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/ahmedtaha1029/tally/internal/ledger"
)

var ErrAccountNotFound = errors.New("account not found")
var ErrInsufficientFunds = errors.New("insufficient funds")
var ErrInvalidAccount = errors.New("account does not exist or does not match the transaction currency")
var ErrIdempotencyKeyReused = errors.New("idempotency key was already used with a different request")

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

type Store struct {
	db *sql.DB
}

func New(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) CreateAccount(ctx context.Context, name, currency string, allowNegative bool) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO accounts (name, currency, allow_negative) VALUES ($1, $2, $3) RETURNING id`,
		name, currency, allowNegative,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("create account: %w", err)
	}
	return id, nil
}

func (s *Store) PostTransaction(ctx context.Context, key string, txn ledger.Transaction) (string, bool, error) {
	if err := txn.Validate(); err != nil {
		return "", false, err
	}
	hash, err := hashTransaction(txn)
	if err != nil {
		return "", false, fmt.Errorf("hash transaction: %w", err)
	}

	dbTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, fmt.Errorf("begin transaction: %w", err)
	}
	defer dbTx.Rollback()

	// 1. Claim the key FIRST. If another request is claiming the same key right
	// now, this INSERT waits until that request commits or rolls back.
	res, err := dbTx.ExecContext(ctx,
		`INSERT INTO idempotency_keys (idempotency_key, request_hash)
		 VALUES ($1, $2)
		 ON CONFLICT (idempotency_key) DO NOTHING`,
		key, hash,
	)
	if err != nil {
		return "", false, fmt.Errorf("claim idempotency key: %w", err)
	}
	claimed, err := res.RowsAffected()
	if err != nil {
		return "", false, fmt.Errorf("claim idempotency key: %w", err)
	}
	if claimed == 0 {
		// The key already exists: this is a retry (or a misuse).
		return replayStored(ctx, dbTx, key, hash)
	}

	// 2. A new key: lock the accounts and check funds, as before.
	if err := lockAndCheckFunds(ctx, dbTx, txn); err != nil {
		return "", false, err
	}

	// 3. Insert the transaction and its entries.
	var txnID string
	err = dbTx.QueryRowContext(ctx,
		`INSERT INTO transactions (description, currency) VALUES ($1, $2) RETURNING id`,
		txn.Description, txn.Currency,
	).Scan(&txnID)
	if err != nil {
		return "", false, fmt.Errorf("insert transaction: %w", err)
	}

	for i, e := range txn.Entries {
		if _, err := dbTx.ExecContext(ctx,
			`INSERT INTO entries (transaction_id, account_id, direction, amount, currency)
			 VALUES ($1, $2, $3, $4, $5)`,
			txnID, e.AccountID, string(e.Direction), e.Amount, txn.Currency,
		); err != nil {
			if isForeignKeyViolation(err) {
				return "", false, fmt.Errorf("insert entry %d: %w", i, ErrInvalidAccount)
			}
			return "", false, fmt.Errorf("insert entry %d: %w", i, err)
		}
	}

	// 4. Remember which transaction this key produced.
	if _, err := dbTx.ExecContext(ctx,
		`UPDATE idempotency_keys SET transaction_id = $1 WHERE idempotency_key = $2`,
		txnID, key,
	); err != nil {
		return "", false, fmt.Errorf("save idempotency key: %w", err)
	}

	if err := dbTx.Commit(); err != nil {
		return "", false, fmt.Errorf("commit: %w", err)
	}
	return txnID, false, nil
}

// GetBalance returns credits minus debits for the account, in minor units.
func (s *Store) GetBalance(ctx context.Context, accountID string) (int64, error) {
	var balance int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(
			CASE e.direction WHEN 'credit' THEN e.amount ELSE -e.amount END
		), 0)::bigint
		FROM accounts a
		LEFT JOIN entries e ON e.account_id = a.id
		WHERE a.id = $1
		GROUP BY a.id`, accountID).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrAccountNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("get balance: %w", err)
	}
	return balance, nil
}

// lockAndCheckFunds locks every account the transaction touches, then rejects
// the transaction if it would overdraw an account that doesn't allow negatives.
func lockAndCheckFunds(ctx context.Context, dbTx *sql.Tx, txn ledger.Transaction) error {
	// Net change per account, using the balance convention: credits +, debits -.
	changes := make(map[string]int64)
	for _, e := range txn.Entries {
		if e.Direction == ledger.Credit {
			changes[e.AccountID] += e.Amount
		} else {
			changes[e.AccountID] -= e.Amount
		}
	}

	// Lock in sorted order so two opposite transfers can't deadlock.
	ids := make([]string, 0, len(changes))
	for id := range changes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		var allowNegative bool
		err := dbTx.QueryRowContext(ctx,
			`SELECT allow_negative FROM accounts WHERE id = $1 FOR UPDATE`, id,
		).Scan(&allowNegative)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("account %s: %w", id, ErrInvalidAccount)
		}
		if err != nil {
			return fmt.Errorf("lock account %s: %w", id, err)
		}

		change := changes[id]
		if allowNegative || change >= 0 {
			continue // nothing to check
		}

		// A separate statement, AFTER the lock, so it sees every committed entry.
		var balance int64
		err = dbTx.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(CASE direction WHEN 'credit' THEN amount ELSE -amount END), 0)::bigint
			FROM entries WHERE account_id = $1`, id,
		).Scan(&balance)
		if err != nil {
			return fmt.Errorf("read balance of %s: %w", id, err)
		}
		if balance+change < 0 {
			return fmt.Errorf("account %s: %w", id, ErrInsufficientFunds)
		}
	}
	return nil
}

// hashTransaction fingerprints a request. The same transaction content always
// gives the same hash, no matter how the original JSON was spaced or ordered.
func hashTransaction(txn ledger.Transaction) (string, error) {
	b, err := json.Marshal(txn)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// replayStored handles a key that already exists: it either returns the
// original transaction id or rejects a key reused for a different request.
func replayStored(ctx context.Context, dbTx *sql.Tx, key, hash string) (string, bool, error) {
	var storedHash string
	var txnID sql.NullString
	err := dbTx.QueryRowContext(ctx,
		`SELECT request_hash, transaction_id FROM idempotency_keys WHERE idempotency_key = $1`, key,
	).Scan(&storedHash, &txnID)
	if err != nil {
		return "", false, fmt.Errorf("read idempotency key: %w", err)
	}
	if storedHash != hash {
		return "", false, ErrIdempotencyKeyReused
	}
	if !txnID.Valid {
		return "", false, errors.New("idempotency key has no transaction")
	}
	return txnID.String, true, nil
}
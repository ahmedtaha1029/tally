package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/ahmedtaha1029/tally/internal/ledger"
)

var ErrAccountNotFound = errors.New("account not found")

var ErrInvalidAccount = errors.New("account does not exist or does not match the transaction currency")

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

func (s *Store) CreateAccount(ctx context.Context, name, currency string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO accounts (name, currency) VALUES ($1, $2) RETURNING id`,
		name, currency,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("create account: %w", err)
	}
	return id, nil
}

func (s *Store) PostTransaction(ctx context.Context, txn ledger.Transaction) (string, error) {
	if err := txn.Validate(); err != nil {
		return "", err
	}

	dbTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin transaction: %w", err)
	}
	defer dbTx.Rollback()

	var txnID string
	err = dbTx.QueryRowContext(ctx,
		`INSERT INTO transactions (description, currency) VALUES ($1, $2) RETURNING id`,
		txn.Description, txn.Currency,
	).Scan(&txnID)
	if err != nil {
		return "", fmt.Errorf("insert transaction: %w", err)
	}

	for i, e := range txn.Entries {
		if _, err := dbTx.ExecContext(ctx,
			`INSERT INTO entries (transaction_id, account_id, direction, amount, currency)
			 VALUES ($1, $2, $3, $4, $5)`,
			txnID, e.AccountID, string(e.Direction), e.Amount, txn.Currency,
		); err != nil {
			if isForeignKeyViolation(err) {
				return "", fmt.Errorf("insert entry %d: %w", i, ErrInvalidAccount)
			}
			return "", fmt.Errorf("insert entry %d: %w", i, err)
		}
	}

	if err := dbTx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return txnID, nil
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
package ledger

import (
	"errors"
	"fmt"
)

type Direction string

const (
	Debit  Direction = "debit"
	Credit Direction = "credit"
)

// Entry is one line of a transaction.
//
// Amount is in minor units (cents for USD/EUR), never a float, and is
// always positive. Direction carries the "sign".
type Entry struct {
	AccountID string
	Direction Direction
	Amount    int64
}

// Transaction is a group of entries that must balance:
// total debits == total credits.
type Transaction struct {
	Description string
	Currency    string
	Entries     []Entry
}

// Sentinel errors. Callers (and tests) check for these with errors.Is.
var (
	ErrNoCurrency       = errors.New("currency is required")
	ErrTooFewEntries    = errors.New("transaction needs at least two entries")
	ErrMissingAccount   = errors.New("entry needs an account id")
	ErrInvalidAmount    = errors.New("entry amount must be positive")
	ErrInvalidDirection = errors.New("entry direction must be debit or credit")
	ErrUnbalanced       = errors.New("debits and credits do not balance")
)

// Validate checks the transaction against the double-entry rules.
// It returns nil if the transaction is valid.
func (t Transaction) Validate() error {
	if t.Currency == "" {
		return ErrNoCurrency
	}
	if len(t.Entries) < 2 {
		return ErrTooFewEntries
	}

	var debits, credits int64
	for i, e := range t.Entries {
		if e.AccountID == "" {
			return fmt.Errorf("entry %d: %w", i, ErrMissingAccount)
		}
		if e.Amount <= 0 {
			return fmt.Errorf("entry %d: %w", i, ErrInvalidAmount)
		}
		switch e.Direction {
		case Debit:
			debits += e.Amount
		case Credit:
			credits += e.Amount
		default:
			return fmt.Errorf("entry %d: %w", i, ErrInvalidDirection)
		}
	}

	if debits != credits {
		return fmt.Errorf("%w: debits=%d credits=%d", ErrUnbalanced, debits, credits)
	}
	return nil
}

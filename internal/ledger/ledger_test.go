package ledger

import (
	"errors"
	"testing"
)

func TestTransactionValidate(t *testing.T) {
	tests := []struct {
		name    string
		tx      Transaction
		wantErr error // nil means "should be valid"
	}{
		{
			name: "balanced two-entry transfer",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 1000},
					{AccountID: "savings", Direction: Credit, Amount: 1000},
				},
			},
			wantErr: nil,
		},
		{
			name: "balanced split across three entries",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 1000},
					{AccountID: "rent", Direction: Credit, Amount: 600},
					{AccountID: "savings", Direction: Credit, Amount: 400},
				},
			},
			wantErr: nil,
		},
		{
			name: "unbalanced",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 1000},
					{AccountID: "savings", Direction: Credit, Amount: 999},
				},
			},
			wantErr: ErrUnbalanced,
		},
		{
			name: "missing currency",
			tx: Transaction{
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 1000},
					{AccountID: "savings", Direction: Credit, Amount: 1000},
				},
			},
			wantErr: ErrNoCurrency,
		},
		{
			name: "single entry",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 1000},
				},
			},
			wantErr: ErrTooFewEntries,
		},
		{
			name: "zero amount",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: 0},
					{AccountID: "savings", Direction: Credit, Amount: 0},
				},
			},
			wantErr: ErrInvalidAmount,
		},
		{
			name: "negative amount",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: Debit, Amount: -500},
					{AccountID: "savings", Direction: Credit, Amount: -500},
				},
			},
			wantErr: ErrInvalidAmount,
		},
		{
			name: "bad direction",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "checking", Direction: "sideways", Amount: 1000},
					{AccountID: "savings", Direction: Credit, Amount: 1000},
				},
			},
			wantErr: ErrInvalidDirection,
		},
		{
			name: "missing account id",
			tx: Transaction{
				Currency: "USD",
				Entries: []Entry{
					{AccountID: "", Direction: Debit, Amount: 1000},
					{AccountID: "savings", Direction: Credit, Amount: 1000},
				},
			},
			wantErr: ErrMissingAccount,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.tx.Validate()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/joho/godotenv"

	"github.com/ahmedtaha1029/tally/internal/config"
	"github.com/ahmedtaha1029/tally/internal/db"
	"github.com/ahmedtaha1029/tally/internal/ledger"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()

	// Tests run inside internal/store, so the root .env is two folders up.
	_ = godotenv.Load("../../.env")

	cfg := config.LoadConfig()
	conn, err := db.ConnectDb(cfg.DBDSN)
	if err != nil {
		t.Skipf("database not available: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	return New(conn)
}

func newAccount(t *testing.T, s *Store, currency string) string {
	t.Helper()
	id, err := s.CreateAccount(context.Background(), "test account", currency)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	return id
}

func assertBalance(t *testing.T, s *Store, accountID string, want int64) {
	t.Helper()
	got, err := s.GetBalance(context.Background(), accountID)
	if err != nil {
		t.Fatalf("GetBalance: %v", err)
	}
	if got != want {
		t.Errorf("balance = %d, want %d", got, want)
	}
}

func TestPostTransaction_Valid(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	checking := newAccount(t, s, "USD")
	savings := newAccount(t, s, "USD")

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Description: "move money",
		Currency:    "USD",
		Entries: []ledger.Entry{
			{AccountID: checking, Direction: ledger.Debit, Amount: 1000},
			{AccountID: savings, Direction: ledger.Credit, Amount: 1000},
		},
	})
	if err != nil {
		t.Fatalf("PostTransaction: %v", err)
	}

	// Convention: balance = credits - debits.
	assertBalance(t, s, checking, -1000)
	assertBalance(t, s, savings, 1000)
}

func TestPostTransaction_Unbalanced(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	a := newAccount(t, s, "USD")
	b := newAccount(t, s, "USD")

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: a, Direction: ledger.Debit, Amount: 1000},
			{AccountID: b, Direction: ledger.Credit, Amount: 999},
		},
	})
	if !errors.Is(err, ledger.ErrUnbalanced) {
		t.Fatalf("error = %v, want ErrUnbalanced", err)
	}

	assertBalance(t, s, a, 0)
	assertBalance(t, s, b, 0)
}

func TestPostTransaction_RollsBackWhenSecondEntryFails(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	a := newAccount(t, s, "USD")
	missing := "00000000-0000-0000-0000-000000000000" // valid UUID, no such account

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: a, Direction: ledger.Debit, Amount: 500},
			{AccountID: missing, Direction: ledger.Credit, Amount: 500},
		},
	})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	// The first entry was inserted before the second one failed.
	// If rollback works, account a still has nothing.
	assertBalance(t, s, a, 0)
}

func TestPostTransaction_CurrencyMismatch(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	usd := newAccount(t, s, "USD")
	eur := newAccount(t, s, "EUR")

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: usd, Direction: ledger.Debit, Amount: 700},
			{AccountID: eur, Direction: ledger.Credit, Amount: 700},
		},
	})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	assertBalance(t, s, usd, 0)
	assertBalance(t, s, eur, 0)
}

func TestGetBalance(t *testing.T) {
	s := newTestStore(t)

	// An existing account with no entries is 0, not an error.
	assertBalance(t, s, newAccount(t, s, "USD"), 0)

	// An account that doesn't exist is an error.
	_, err := s.GetBalance(context.Background(), "00000000-0000-0000-0000-000000000000")
	if !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("error = %v, want ErrAccountNotFound", err)
	}
}
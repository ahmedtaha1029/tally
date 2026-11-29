package store

import (
	"context"
	"errors"
	"testing"
	"sync"
	"sync/atomic"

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
	return newAccountWith(t, s, currency, false)
}

func newAccountWith(t *testing.T, s *Store, currency string, allowNegative bool) string {
	t.Helper()
	id, err := s.CreateAccount(context.Background(), "test account", currency, allowNegative)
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

	checking := newAccountWith(t, s, "USD", true) // allowed to be debited with no funds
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

func TestPostTransaction_InsufficientFunds(t *testing.T) {
	s := newTestStore(t)

	poor := newAccount(t, s, "USD") // can't go negative, has nothing
	other := newAccount(t, s, "USD")

	_, err := s.PostTransaction(context.Background(), ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: poor, Direction: ledger.Debit, Amount: 100},
			{AccountID: other, Direction: ledger.Credit, Amount: 100},
		},
	})
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("error = %v, want ErrInsufficientFunds", err)
	}
	assertBalance(t, s, poor, 0)
	assertBalance(t, s, other, 0)
}

func TestPostTransaction_NoDoubleSpend(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	source := newAccountWith(t, s, "USD", true) // allowed to go negative
	wallet := newAccount(t, s, "USD")
	sink := newAccount(t, s, "USD")

	// Fund the wallet with exactly 1000.
	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: source, Direction: ledger.Debit, Amount: 1000},
			{AccountID: wallet, Direction: ledger.Credit, Amount: 1000},
		},
	})
	if err != nil {
		t.Fatalf("funding: %v", err)
	}

	// 20 goroutines each try to spend 100. Only 10 can succeed.
	const attempts = 20
	var wg sync.WaitGroup
	var succeeded, rejected atomic.Int32

	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.PostTransaction(ctx, ledger.Transaction{
				Currency: "USD",
				Entries: []ledger.Entry{
					{AccountID: wallet, Direction: ledger.Debit, Amount: 100},
					{AccountID: sink, Direction: ledger.Credit, Amount: 100},
				},
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrInsufficientFunds):
				rejected.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if succeeded.Load() != 10 || rejected.Load() != 10 {
		t.Errorf("succeeded=%d rejected=%d, want 10 and 10", succeeded.Load(), rejected.Load())
	}
	assertBalance(t, s, wallet, 0)
	assertBalance(t, s, sink, 1000)
}

func TestPostTransaction_MissingAccount(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	a := newAccountWith(t, s, "USD", true)
	missing := "00000000-0000-0000-0000-000000000000" // valid UUID, no such account

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: a, Direction: ledger.Debit, Amount: 500},
			{AccountID: missing, Direction: ledger.Credit, Amount: 500},
		},
	})
	if !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("error = %v, want ErrInvalidAccount", err)
	}

	assertBalance(t, s, a, 0)
}

func TestPostTransaction_CurrencyMismatch_RollsBack(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	usd := newAccountWith(t, s, "USD", true)
	eur := newAccount(t, s, "EUR")

	_, err := s.PostTransaction(ctx, ledger.Transaction{
		Currency: "USD",
		Entries: []ledger.Entry{
			{AccountID: usd, Direction: ledger.Debit, Amount: 700},
			{AccountID: eur, Direction: ledger.Credit, Amount: 700},
		},
	})
	if !errors.Is(err, ErrInvalidAccount) {
		t.Fatalf("error = %v, want ErrInvalidAccount", err)
	}

	// The first entry (the USD debit) was inserted before the second one
	// failed the foreign key. If rollback works, neither account kept anything.
	assertBalance(t, s, usd, 0)
	assertBalance(t, s, eur, 0)
}
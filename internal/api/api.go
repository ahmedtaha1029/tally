package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/ahmedtaha1029/tally/internal/ledger"
	"github.com/ahmedtaha1029/tally/internal/store"
)

// Store is what the API needs from the storage layer.
// *store.Store satisfies it automatically.
type Store interface {
	CreateAccount(ctx context.Context, name, currency string, allowNegative bool) (string, error)
	PostTransaction(ctx context.Context, key string, txn ledger.Transaction) (id string, replayed bool, err error)
	GetBalance(ctx context.Context, accountID string) (int64, error)
}

type API struct {
	store Store
}

func New(s Store) *API {
	return &API{store: s}
}

func (a *API) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /accounts", a.createAccount)
	mux.HandleFunc("POST /transactions", a.postTransaction)
	mux.HandleFunc("GET /accounts/{id}/balance", a.getBalance)
	return mux
}

var (
	uuidRe     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
)

// Request and response shapes. These are separate from the domain types
// so the ledger package never needs to know about JSON.
type createAccountRequest struct {
	Name          string `json:"name"`
	Currency      string `json:"currency"`
	AllowNegative bool   `json:"allow_negative"`
}

type entryRequest struct {
	AccountID string `json:"account_id"`
	Direction string `json:"direction"`
	Amount    int64  `json:"amount"`
}

type postTransactionRequest struct {
	Description string         `json:"description"`
	Currency    string         `json:"currency"`
	Entries     []entryRequest `json:"entries"`
}

type idResponse struct {
	ID string `json:"id"`
}

type balanceResponse struct {
	AccountID string `json:"account_id"`
	Balance   int64  `json:"balance"` // credits minus debits, in minor units
}

func (a *API) createAccount(w http.ResponseWriter, r *http.Request) {
	var req createAccountRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == "" || len(req.Name) > 255 {
		writeError(w, http.StatusBadRequest, "name is required and must be at most 255 bytes")
		return
	}
	if !currencyRe.MatchString(req.Currency) {
		writeError(w, http.StatusBadRequest, "currency must be 3 uppercase letters, e.g. USD")
		return
	}

	id, err := a.store.CreateAccount(r.Context(), req.Name, req.Currency, req.AllowNegative)
	if err != nil {
		handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, idResponse{ID: id})
}

func (a *API) postTransaction(w http.ResponseWriter, r *http.Request) {
	var req postTransactionRequest
	key := r.Header.Get("Idempotency-Key")

	if key == "" || len(key) > 255 {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header is required and must be at most 255 bytes")
		return
	}

	if !decodeJSON(w, r, &req) {
		return
	}
	if !currencyRe.MatchString(req.Currency) {
		writeError(w, http.StatusBadRequest, "currency must be 3 uppercase letters, e.g. USD")
		return
	}
	if len(req.Description) > 255 {
		writeError(w, http.StatusBadRequest, "description must be at most 255 bytes")
		return
	}

	txn := ledger.Transaction{
		Description: req.Description,
		Currency:    req.Currency,
	}
	for _, e := range req.Entries {
		// An empty id is reported by ledger.Validate; a malformed one is caught here.
		if e.AccountID != "" && !uuidRe.MatchString(e.AccountID) {
			writeError(w, http.StatusBadRequest, "account_id must be a valid UUID")
			return
		}
		txn.Entries = append(txn.Entries, ledger.Entry{
			AccountID: e.AccountID,
			Direction: ledger.Direction(e.Direction),
			Amount:    e.Amount,
		})
	}

	id, replayed, err := a.store.PostTransaction(r.Context(), key, txn)
	if err != nil {
		handleError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	writeJSON(w, http.StatusCreated, idResponse{ID: id})
}

func (a *API) getBalance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, "account id must be a valid UUID")
		return
	}

	balance, err := a.store.GetBalance(r.Context(), id)
	if err != nil {
		handleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, balanceResponse{AccountID: id, Balance: balance})
}

// Errors from the ledger package that mean "the client sent something invalid".
var validationErrors = []error{
	ledger.ErrNoCurrency,
	ledger.ErrTooFewEntries,
	ledger.ErrMissingAccount,
	ledger.ErrInvalidAmount,
	ledger.ErrInvalidDirection,
	ledger.ErrUnbalanced,
}

func isValidationError(err error) bool {
	for _, target := range validationErrors {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func handleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrAccountNotFound):
		writeError(w, http.StatusNotFound, "account not found")
	case errors.Is(err, store.ErrInvalidAccount):
		writeError(w, http.StatusBadRequest, "an account does not exist or its currency does not match the transaction")
	case isValidationError(err):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrInsufficientFunds):
		writeError(w, http.StatusUnprocessableEntity, "insufficient funds")
	case errors.Is(err, store.ErrIdempotencyKeyReused):
		writeError(w, http.StatusUnprocessableEntity, "Idempotency-Key was already used with a different request")
	default:
		// Never leak internal details to the client; log them instead.
		loggerFrom(r.Context()).Error("internal error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB limit
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
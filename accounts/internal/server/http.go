package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/okteto/messages/accounts/internal/baggage"
	"github.com/okteto/messages/accounts/internal/store"
)

// NewHTTP returns the REST API of the accounts domain.
func NewHTTP(s *store.Store) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("GET /v2/accounts", func(w http.ResponseWriter, r *http.Request) {
		accounts, err := s.List(r.Context())
		if err != nil {
			slog.Error("list accounts failed", "error", err)
			writeError(w, http.StatusInternalServerError, "could not list the accounts")
			return
		}
		writeJSON(w, http.StatusOK, accounts)
	})

	mux.HandleFunc("GET /v2/accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		account, err := s.Get(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if err != nil {
			slog.Error("get account failed", "error", err)
			writeError(w, http.StatusInternalServerError, "could not read the account")
			return
		}
		writeJSON(w, http.StatusOK, account)
	})

	// The store chooses the database of a request by its baggage header.
	return baggage.Middleware(mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

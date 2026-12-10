// Package api is the REST API of the messages domain.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	accountsv1 "github.com/okteto/messages/messages/gen/accounts/v1"
	"github.com/okteto/messages/messages/internal/queue"
	"github.com/okteto/messages/messages/internal/store"
)

type API struct {
	Store     *store.Store
	Publisher *queue.Publisher
	Accounts  accountsv1.AccountsServiceClient
	// ServedBy identifies this component, such as messages-api@staging.
	ServedBy string
}

type sendRequest struct {
	AccountID string `json:"account_id"`
	To        string `json:"to"`
	Body      string `json:"body"`
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v2/messages", a.send)
	mux.HandleFunc("GET /v2/messages", a.list)
	mux.HandleFunc("GET /v2/messages/{id}", a.get)
	return mux
}

func (a *API) send(w http.ResponseWriter, r *http.Request) {
	var req sendRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be a JSON object")
		return
	}
	req.AccountID, req.To = strings.TrimSpace(req.AccountID), strings.TrimSpace(req.To)
	if req.AccountID == "" || req.To == "" || strings.TrimSpace(req.Body) == "" {
		writeError(w, http.StatusBadRequest, "account_id, to and body are required")
		return
	}

	callCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	auth, err := a.Accounts.Authorize(callCtx, &accountsv1.AuthorizeRequest{AccountId: req.AccountID})
	if err != nil {
		slog.Error("authorize failed", "account", req.AccountID, "error", err)
		writeError(w, http.StatusBadGateway, "could not reach the accounts service")
		return
	}
	if !auth.GetAuthorized() {
		writeError(w, http.StatusForbidden, auth.GetReason())
		return
	}

	message, err := a.Store.Create(r.Context(), req.AccountID, req.To, req.Body, []string{a.ServedBy, auth.GetServedBy()})
	if err != nil {
		slog.Error("create message failed", "error", err)
		writeError(w, http.StatusInternalServerError, "could not store the message")
		return
	}

	if err := a.Publisher.Publish(r.Context(), queue.Delivery{MessageID: message.ID}); err != nil {
		slog.Error("publish failed", "message", message.ID, "error", err)
		// Nobody will deliver it: don't leave it queued forever.
		if _, err := a.Store.Finish(context.WithoutCancel(r.Context()), message.ID, store.StatusFailed, "could not queue the message", nil); err != nil {
			slog.Error("could not mark the message as failed", "message", message.ID, "error", err)
		}
		writeError(w, http.StatusServiceUnavailable, "could not queue the message")
		return
	}

	slog.Info("message queued", "message", message.ID, "account", message.AccountID)
	writeJSON(w, http.StatusAccepted, message)
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	messages, err := a.Store.List(r.Context(), 50)
	if err != nil {
		slog.Error("list messages failed", "error", err)
		writeError(w, http.StatusInternalServerError, "could not list the messages")
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	message, err := a.Store.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		slog.Error("get message failed", "error", err)
		writeError(w, http.StatusInternalServerError, "could not read the message")
		return
	}
	writeJSON(w, http.StatusOK, message)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

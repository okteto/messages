// Package api is the REST API of the delivery domain.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	accountsv1 "github.com/okteto/messages/delivery/gen/accounts/v1"
	"github.com/okteto/messages/delivery/internal/baggage"
	"github.com/okteto/messages/delivery/internal/catalog"
	"github.com/okteto/messages/delivery/internal/queue"
	"github.com/okteto/messages/delivery/internal/store"
)

type API struct {
	Store     *store.Store
	Publisher *queue.Publisher
	Accounts  accountsv1.AccountsServiceClient
}

type sendRequest struct {
	AccountID string `json:"account_id"`
	// Type is the id of a type of message, such as text.
	Type string `json:"type"`
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v2/messages", a.send)
	mux.HandleFunc("GET /v2/messages", a.list)
	mux.HandleFunc("GET /v2/messages/types", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, catalog.Types)
	})
	mux.HandleFunc("GET /v2/messages/{id}", a.get)
	// The context of every request carries its baggage header, so the gRPC
	// calls and the messages that the request triggers propagate it.
	return baggage.Middleware(mux)
}

func (a *API) send(w http.ResponseWriter, r *http.Request) {
	var req sendRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be a JSON object")
		return
	}
	req.AccountID, req.Type = strings.TrimSpace(req.AccountID), strings.TrimSpace(req.Type)
	if req.AccountID == "" || req.Type == "" {
		writeError(w, http.StatusBadRequest, "account_id and type are required")
		return
	}
	messageType, found := catalog.Find(req.Type)
	if !found {
		writeError(w, http.StatusBadRequest, "unknown type of message")
		return
	}

	id, err := store.NewID()
	if err != nil {
		slog.Error("create message failed", "error", err)
		writeError(w, http.StatusInternalServerError, "could not store the message")
		return
	}
	log := slog.With("message", id, "account", req.AccountID, "type", messageType.ID, "cost", messageType.Cost)
	if value := baggage.FromContext(r.Context()); value != "" {
		log = log.With("baggage", value)
	}

	callCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	auth, err := a.Accounts.Authorize(callCtx, &accountsv1.AuthorizeRequest{AccountId: req.AccountID, Amount: messageType.Cost, MessageId: id})
	if err != nil {
		log.Error("authorize failed", "error", err)
		writeError(w, http.StatusBadGateway, "could not reach the accounts service")
		return
	}
	if !auth.GetAuthorized() {
		log.Info("message rejected", "reason", auth.GetReason())
		writeError(w, http.StatusForbidden, auth.GetReason())
		return
	}

	message, err := a.Store.Create(r.Context(), id, req.AccountID, messageType.ID, messageType.Cost)
	if err != nil {
		log.Error("create message failed", "error", err)
		writeError(w, http.StatusInternalServerError, "could not store the message")
		return
	}

	if err := a.Publisher.Publish(r.Context(), queue.Delivery{MessageID: message.ID}); err != nil {
		log.Error("publish failed", "error", err)
		// Nobody will deliver it: don't leave it queued forever.
		if _, err := a.Store.Finish(context.WithoutCancel(r.Context()), message.ID, store.StatusFailed, "could not queue the message"); err != nil {
			log.Error("could not mark the message as failed", "error", err)
		}
		writeError(w, http.StatusServiceUnavailable, "could not queue the message")
		return
	}

	log.Info("message queued")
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

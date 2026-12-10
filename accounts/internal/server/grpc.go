// Package server has the gRPC and REST servers of the accounts domain.
package server

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountsv1 "github.com/okteto/messages/accounts/gen/accounts/v1"
	"github.com/okteto/messages/accounts/internal/store"
)

// GRPC implements the internal API of the accounts domain.
type GRPC struct {
	accountsv1.UnimplementedAccountsServiceServer

	Store *store.Store
	// ServedBy identifies this component, such as accounts-grpc@staging.
	ServedBy string
}

func (g *GRPC) Authorize(ctx context.Context, req *accountsv1.AuthorizeRequest) (*accountsv1.AuthorizeResponse, error) {
	if req.GetAccountId() == "" {
		return nil, status.Error(codes.InvalidArgument, "account_id is required")
	}

	account, err := g.Store.Get(ctx, req.GetAccountId())
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &accountsv1.AuthorizeResponse{Reason: err.Error(), ServedBy: g.ServedBy}, nil
	case err != nil:
		slog.Error("authorize failed", "account", req.GetAccountId(), "error", err)
		return nil, status.Error(codes.Internal, "could not read the account")
	case account.Balance < store.MessageCost:
		return &accountsv1.AuthorizeResponse{Reason: store.ErrInsufficientBalance.Error(), ServedBy: g.ServedBy}, nil
	}

	slog.Info("authorized", "account", account.ID, "balance", account.Balance)
	return &accountsv1.AuthorizeResponse{Authorized: true, ServedBy: g.ServedBy}, nil
}

func (g *GRPC) Charge(ctx context.Context, req *accountsv1.ChargeRequest) (*accountsv1.ChargeResponse, error) {
	if req.GetAccountId() == "" || req.GetMessageId() == "" {
		return nil, status.Error(codes.InvalidArgument, "account_id and message_id are required")
	}

	balance, err := g.Store.Charge(ctx, req.GetAccountId(), req.GetMessageId())
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrInsufficientBalance):
		return &accountsv1.ChargeResponse{Reason: err.Error(), Balance: balance, ServedBy: g.ServedBy}, nil
	case err != nil:
		slog.Error("charge failed", "account", req.GetAccountId(), "message", req.GetMessageId(), "error", err)
		return nil, status.Error(codes.Internal, "could not charge the account")
	}

	slog.Info("charged", "account", req.GetAccountId(), "message", req.GetMessageId(), "balance", balance)
	return &accountsv1.ChargeResponse{Charged: true, Balance: balance, ServedBy: g.ServedBy}, nil
}

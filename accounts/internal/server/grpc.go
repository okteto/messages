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
}

func (g *GRPC) Authorize(ctx context.Context, req *accountsv1.AuthorizeRequest) (*accountsv1.AuthorizeResponse, error) {
	if req.GetAccountId() == "" || req.GetAmount() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "account_id and a positive amount are required")
	}
	log := slog.With("message", req.GetMessageId(), "account", req.GetAccountId(), "amount", req.GetAmount())

	account, err := g.Store.Get(ctx, req.GetAccountId())
	switch {
	case errors.Is(err, store.ErrNotFound):
		log.Info("not authorized", "reason", err.Error())
		return &accountsv1.AuthorizeResponse{Reason: err.Error()}, nil
	case err != nil:
		log.Error("authorize failed", "error", err)
		return nil, status.Error(codes.Internal, "could not read the account")
	case account.Balance < req.GetAmount():
		log.Info("not authorized", "reason", store.ErrInsufficientBalance.Error(), "balance", account.Balance)
		return &accountsv1.AuthorizeResponse{Reason: store.ErrInsufficientBalance.Error()}, nil
	}

	log.Info("authorized", "balance", account.Balance)
	return &accountsv1.AuthorizeResponse{Authorized: true}, nil
}

func (g *GRPC) Charge(ctx context.Context, req *accountsv1.ChargeRequest) (*accountsv1.ChargeResponse, error) {
	if req.GetAccountId() == "" || req.GetMessageId() == "" || req.GetAmount() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "account_id, message_id and a positive amount are required")
	}
	log := slog.With("message", req.GetMessageId(), "account", req.GetAccountId(), "amount", req.GetAmount())

	balance, err := g.Store.Charge(ctx, req.GetAccountId(), req.GetMessageId(), req.GetAmount())
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrInsufficientBalance):
		log.Info("not charged", "reason", err.Error(), "balance", balance)
		return &accountsv1.ChargeResponse{Reason: err.Error(), Balance: balance}, nil
	case err != nil:
		log.Error("charge failed", "error", err)
		return nil, status.Error(codes.Internal, "could not charge the account")
	}

	log.Info("charged", "balance", balance)
	return &accountsv1.ChargeResponse{Charged: true, Balance: balance}, nil
}

// The accounts binary runs one component of the accounts domain:
//
//	accounts api    REST API behind /v2/accounts
//	accounts grpc   internal gRPC API used by other domains
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"

	accountsv1 "github.com/okteto/messages/accounts/gen/accounts/v1"
	"github.com/okteto/messages/accounts/internal/baggage"
	"github.com/okteto/messages/accounts/internal/server"
	"github.com/okteto/messages/accounts/internal/store"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: accounts <api|grpc>")
		os.Exit(2)
	}
	component := os.Args[1]

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var run func(context.Context, *store.Store) error
	switch component {
	case "api":
		run = runAPI
	case "grpc":
		run = runGRPC
	default:
		fmt.Fprintf(os.Stderr, "unknown component %q: use api or grpc\n", component)
		os.Exit(2)
	}

	// Every log line says which service wrote it, and in which namespace.
	slog.SetDefault(slog.Default().With("service", "accounts-"+component, "namespace", env("NAMESPACE", "local")))

	s, err := store.Open(ctx, env("DATABASE_URL", "postgres://accounts:accounts@accounts-postgresql:5432/accounts"))
	if err != nil {
		fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		fatal(fmt.Errorf("migrations failed: %w", err))
	}

	if err := run(ctx, s); err != nil {
		fatal(err)
	}
}

func runAPI(ctx context.Context, s *store.Store) error {
	srv := &http.Server{Addr: env("HTTP_ADDR", ":8080"), Handler: server.NewHTTP(s)}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	slog.Info("accounts-api listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runGRPC(ctx context.Context, s *store.Store) error {
	addr := env("GRPC_ADDR", ":9090")
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	srv := grpc.NewServer(grpc.UnaryInterceptor(baggage.UnaryServerInterceptor))
	accountsv1.RegisterAccountsServiceServer(srv, &server.GRPC{Store: s})
	healthv1.RegisterHealthServer(srv, health.NewServer())

	go func() {
		<-ctx.Done()
		srv.GracefulStop()
	}()

	slog.Info("accounts-grpc listening", "addr", addr)
	return srv.Serve(listener)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fatal(err error) {
	slog.Error(err.Error())
	os.Exit(1)
}

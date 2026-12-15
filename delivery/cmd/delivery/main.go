// The delivery binary runs one component of the delivery domain:
//
//	delivery api      REST API behind /v2/messages
//	delivery worker   delivers the messages that the API queued
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	accountsv1 "github.com/okteto/messages/delivery/gen/accounts/v1"
	"github.com/okteto/messages/delivery/internal/api"
	"github.com/okteto/messages/delivery/internal/baggage"
	"github.com/okteto/messages/delivery/internal/queue"
	"github.com/okteto/messages/delivery/internal/store"
	"github.com/okteto/messages/delivery/internal/worker"
)

type deps struct {
	store     *store.Store
	accounts  accountsv1.AccountsServiceClient
	amqpURL   string
	namespace string
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: delivery <api|worker>")
		os.Exit(2)
	}
	component := os.Args[1]

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var run func(context.Context, deps) error
	switch component {
	case "api":
		run = runAPI
	case "worker":
		run = runWorker
	default:
		fmt.Fprintf(os.Stderr, "unknown component %q: use api or worker\n", component)
		os.Exit(2)
	}

	namespace := env("NAMESPACE", "local")
	// Every log line says which service wrote it, and in which namespace.
	slog.SetDefault(slog.Default().With("service", "delivery-"+component, "namespace", namespace))

	s, err := store.Open(ctx, env("DATABASE_URL", "postgres://delivery:delivery@delivery-postgresql:5432/delivery"))
	if err != nil {
		fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		fatal(fmt.Errorf("migrations failed: %w", err))
	}

	// The accounts domain is reached only through its gRPC API, by service name.
	// Every call propagates the baggage header of the request or the message
	// that triggered it.
	conn, err := grpc.NewClient(env("ACCOUNTS_GRPC_ADDR", "accounts-grpc:9090"),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(baggage.UnaryClientInterceptor()))
	if err != nil {
		fatal(err)
	}
	defer conn.Close()

	err = run(ctx, deps{
		store:     s,
		accounts:  accountsv1.NewAccountsServiceClient(conn),
		amqpURL:   env("AMQP_URL", "amqp://delivery:delivery@delivery-rabbitmq:5672/delivery"),
		namespace: namespace,
	})
	if err != nil {
		fatal(err)
	}
}

func runAPI(ctx context.Context, d deps) error {
	publisher := queue.NewPublisher(d.amqpURL)
	defer publisher.Close()

	a := &api.API{
		Store:     d.store,
		Publisher: publisher,
		Accounts:  d.accounts,
	}
	srv := &http.Server{Addr: env("HTTP_ADDR", ":8080"), Handler: a.Handler()}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	slog.Info("delivery-api listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runWorker(ctx context.Context, d deps) error {
	deliveryTime, err := time.ParseDuration(env("DELIVERY_TIME", "500ms"))
	if err != nil {
		return fmt.Errorf("invalid DELIVERY_TIME: %w", err)
	}

	w := &worker.Worker{
		Store:        d.store,
		Accounts:     d.accounts,
		DeliveryTime: deliveryTime,
	}

	slog.Info("delivery-worker started")
	return queue.Consume(ctx, d.amqpURL, w.Handle)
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

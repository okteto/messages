// The frontend binary serves the web page of the Messages app. The page calls
// the REST APIs of the other subsystems through the host it is served from.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/okteto/messages/frontend"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	web, err := fs.Sub(frontend.Web, "web")
	if err != nil {
		fatal(err)
	}
	// Every log line says which service wrote it, and in which namespace.
	slog.SetDefault(slog.Default().With("service", "frontend", "namespace", env("NAMESPACE", "local")))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("GET /", http.FileServerFS(web))

	srv := &http.Server{Addr: env("HTTP_ADDR", ":8080"), Handler: mux}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	slog.Info("frontend listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		fatal(err)
	}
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

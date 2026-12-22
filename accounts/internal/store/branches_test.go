package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/okteto/messages/accounts/internal/baggage"
)

// openStore connects to the PostgreSQL server of TEST_DATABASE_URL.
func openStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	s, err := Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// runBranch runs branch/chart/branch.sh in the container of TEST_POSTGRES_CONTAINER.
func runBranch(t *testing.T, args ...string) {
	t.Helper()
	script, err := os.Open("../../branch/chart/branch.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close()
	cmd := exec.Command("docker", append([]string{"exec", "-i", "-e", "PGUSER=accounts", os.Getenv("TEST_POSTGRES_CONTAINER"), "sh", "-s", "--"}, args...)...)
	cmd.Stdin = script
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("branch.sh %v: %v\n%s", args, err, out)
	}
}

func as(t *testing.T, key string) context.Context {
	return baggage.NewContext(t.Context(), "okteto-divert="+key)
}

func balance(t *testing.T, ctx context.Context, s *Store) int64 {
	t.Helper()
	a, err := s.Get(ctx, "business")
	if err != nil {
		t.Fatal(err)
	}
	return a.Balance
}

func charge(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	id := "test-" + strings.ReplaceAll(t.Name(), "/", "-") + "-" + baggage.DivertKey(ctx)
	if _, err := s.Charge(ctx, "business", id, 1); err != nil {
		t.Fatal(err)
	}
}

func TestBranchName(t *testing.T) {
	if got := BranchName("cindy"); got != "accounts__cindy" {
		t.Fatalf("BranchName(cindy) = %q", got)
	}
	// PostgreSQL would truncate both names to the same one.
	a, b := BranchName(strings.Repeat("a", 60)+"-1"), BranchName(strings.Repeat("a", 60)+"-2")
	if a == b || len(a) > maxNameLength {
		t.Fatalf("got %q and %q, want two different names of up to %d bytes", a, b, maxNameLength)
	}
}

func TestBranchesAreIsolated(t *testing.T) {
	s := openStore(t)
	// The second key doesn't fit in the name of a database.
	cindy, long := "cindy-test", strings.Repeat("a", 60)+"-1"
	runBranch(t, "refresh")
	for _, key := range []string{cindy, long} {
		runBranch(t, "drop", key)
		runBranch(t, "create", key)
		t.Cleanup(func() { runBranch(t, "drop", key) })
	}
	before := balance(t, t.Context(), s)

	charge(t, as(t, cindy), s)

	if got := balance(t, as(t, cindy), s); got != before-1 {
		t.Fatalf("the balance of the branch is %d, want %d", got, before-1)
	}
	if got := balance(t, as(t, long), s); got != before {
		t.Fatalf("the balance of the other branch is %d, want %d", got, before)
	}
	if got := balance(t, t.Context(), s); got != before {
		t.Fatalf("the balance of the shared database is %d, want %d", got, before)
	}
}

func TestBranchLifecycle(t *testing.T) {
	s := openStore(t)
	// A new key in every run: the previous one was deleted a moment ago.
	key := fmt.Sprintf("lifecycle-%d", time.Now().UnixNano())
	runBranch(t, "refresh")
	t.Cleanup(func() { runBranch(t, "drop", key) })

	// Without a branch, the request uses the shared database.
	shared := balance(t, t.Context(), s)
	if got := balance(t, as(t, key), s); got != shared {
		t.Fatalf("got %d without a branch, want the shared balance %d", got, shared)
	}

	runBranch(t, "create", key)
	charge(t, as(t, key), s)

	// Refreshing the golden database doesn't change the branches.
	runBranch(t, "refresh")
	if got := balance(t, as(t, key), s); got != shared-1 {
		t.Fatalf("got %d after a refresh, want %d", got, shared-1)
	}

	// A deleted branch rejects its requests: they don't reach the shared database.
	runBranch(t, "drop", key)
	if _, err := s.Charge(as(t, key), "business", "late", 1); !errors.Is(err, ErrBranchDeleted) {
		t.Fatalf("got %v after deleting the branch, want %v", err, ErrBranchDeleted)
	}
	// Until some time passes, when its key can use the shared database again.
	if _, err := s.pool.Exec(t.Context(), "UPDATE deleted_branches SET deleted_at = now() - interval '2 hours' WHERE key = $1", key); err != nil {
		t.Fatal(err)
	}
	if got := balance(t, as(t, key), s); got != shared {
		t.Fatalf("got %d long after deleting the branch, want the shared balance %d", got, shared)
	}

	// Creating the branch again discards its data, with the service running.
	runBranch(t, "create", key)
	if got := balance(t, as(t, key), s); got != shared {
		t.Fatalf("got %d in the new branch, want %d", got, shared)
	}

	// The same without a request in between, so the pool has dead connections.
	charge(t, as(t, key), s)
	runBranch(t, "reset", key)
	if got := balance(t, as(t, key), s); got != shared {
		t.Fatalf("got %d in the branch created again, want %d", got, shared)
	}
}

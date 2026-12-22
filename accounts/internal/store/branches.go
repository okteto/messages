package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/okteto/messages/accounts/internal/baggage"
)

const (
	branchPrefix = "accounts__"

	// maxNameLength is the length at which PostgreSQL truncates a name.
	maxNameLength = 63

	// Every branch has its own connections to the same server, so a branch
	// that nobody uses must not keep them.
	branchMaxConns        = 4
	branchMaxConnIdleTime = time.Minute
)

const lookup = `
SELECT
	coalesce((SELECT oid FROM pg_database WHERE datname = $1), 0),
	EXISTS (SELECT 1 FROM deleted_branches WHERE key = $2 AND deleted_at > now() - interval '1 hour')`

// branch is an open database branch.
type branch struct {
	oid  uint32
	pool *pgxpool.Pool
}

// BranchName returns the name of the database branch of a divert key.
// branch/chart/branch.sh follows the same rule to create it.
func BranchName(key string) string {
	if name := branchPrefix + key; len(name) <= maxNameLength {
		return name
	}
	sum := sha256.Sum256([]byte(key))
	return branchPrefix + hex.EncodeToString(sum[:])[:40]
}

// db returns the database of a request: the branch of its divert key, or the
// shared database when the request has no key or its key has no branch.
//
// It looks the branch up on every request, so a branch that is created or
// deleted takes effect at once. An error never falls back to the shared
// database, and neither does a request whose branch was deleted in the last
// hour, such as a message that was still in a queue: it would write to the
// shared database without anybody noticing.
func (s *Store) db(ctx context.Context) (*pgxpool.Pool, error) {
	key := baggage.DivertKey(ctx)
	if key == "" {
		return s.pool, nil
	}
	name := BranchName(key)

	// The oid changes when a branch is deleted and created again with the same
	// name. It's 0 when there is no branch.
	var (
		oid     uint32
		deleted bool
	)
	if err := s.pool.QueryRow(ctx, lookup, name, key).Scan(&oid, &deleted); err != nil {
		return nil, fmt.Errorf("could not look up the database branch %q: %w", name, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	current, open := s.branches[name]
	if open && current.oid == oid {
		return current.pool, nil
	}
	if open {
		delete(s.branches, name)
		// Close waits for the requests in progress.
		go current.pool.Close()
	}
	if oid == 0 && deleted {
		return nil, ErrBranchDeleted
	}
	if oid == 0 {
		slog.Info("the divert key has no database branch: using the shared database", "key", key)
		return s.pool, nil
	}

	config := s.pool.Config()
	config.ConnConfig.Database = name
	config.MaxConns = branchMaxConns
	config.MinConns = 0
	config.MaxConnIdleTime = branchMaxConnIdleTime
	// The pool outlives the request that opens it.
	pool, err := pgxpool.NewWithConfig(context.WithoutCancel(ctx), config)
	if err != nil {
		return nil, fmt.Errorf("could not open the database branch %q: %w", name, err)
	}
	slog.Info("using a database branch", "key", key, "database", name)
	s.branches[name] = branch{oid: oid, pool: pool}
	return pool, nil
}

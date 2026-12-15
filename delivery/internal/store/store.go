// Package store is the data access layer of the delivery domain.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	StatusQueued = "queued"
	StatusSent   = "sent"
	StatusFailed = "failed"
)

var ErrNotFound = errors.New("message not found")

type Message struct {
	ID        string `json:"id"`
	AccountID string `json:"account_id"`
	// Type is the type of message, such as text. Cost is what the account pays for it.
	Type   string `json:"type"`
	Cost   int64  `json:"cost"`
	Status string `json:"status"`
	// Error explains why the message failed. Empty unless the status is failed.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL, waiting for it to accept connections.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("invalid database url: %w", err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return &Store{pool: pool}, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("database not reachable: %w", err)
		}
		time.Sleep(2 * time.Second)
	}
}

func (s *Store) Close() {
	s.pool.Close()
}

const schema = `
CREATE TABLE IF NOT EXISTS messages (
	id         TEXT PRIMARY KEY,
	account_id TEXT NOT NULL,
	type       TEXT NOT NULL,
	cost       BIGINT NOT NULL,
	status     TEXT NOT NULL,
	error      TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS messages_created_at ON messages (created_at DESC);
`

// Migrate creates the schema. Every component of the domain runs it at
// startup, so it takes a lock to run one at a time.
func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7002)"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const columns = "id, account_id, type, cost, status, error, created_at, updated_at"

func scan(row pgx.Row) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.AccountID, &m.Type, &m.Cost, &m.Status, &m.Error, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	return m, err
}

// Create stores a new message in the queued status. NewID returns its id.
func (s *Store) Create(ctx context.Context, id, accountID, messageType string, cost int64) (Message, error) {
	return scan(s.pool.QueryRow(ctx,
		"INSERT INTO messages (id, account_id, type, cost, status) VALUES ($1, $2, $3, $4, $5) RETURNING "+columns,
		id, accountID, messageType, cost, StatusQueued))
}

func (s *Store) Get(ctx context.Context, id string) (Message, error) {
	return scan(s.pool.QueryRow(ctx, "SELECT "+columns+" FROM messages WHERE id = $1", id))
}

// List returns the most recent messages.
func (s *Store) List(ctx context.Context, limit int) ([]Message, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+columns+" FROM messages ORDER BY created_at DESC LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	messages := []Message{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// Finish moves a queued message to its final status. It reports whether the
// message was still queued: a message that already finished is left untouched.
func (s *Store) Finish(ctx context.Context, id, status, reason string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		"UPDATE messages SET status = $2, error = $3, updated_at = now() WHERE id = $1 AND status = $4",
		id, status, reason, StatusQueued)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// NewID returns the id for a new message.
func NewID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

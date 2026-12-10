// Package store is the data access layer of the accounts domain.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MessageCost is what an account pays for each delivered message.
const MessageCost = 1

var (
	ErrNotFound            = errors.New("account not found")
	ErrInsufficientBalance = errors.New("insufficient balance")
)

type Account struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Balance int64  `json:"balance"`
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
CREATE TABLE IF NOT EXISTS accounts (
	id      TEXT PRIMARY KEY,
	name    TEXT NOT NULL,
	balance BIGINT NOT NULL CHECK (balance >= 0)
);

CREATE TABLE IF NOT EXISTS charges (
	message_id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts (id),
	amount     BIGINT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO accounts (id, name, balance) VALUES
	('demo', 'Demo account', 1000),
	('empty', 'Account without balance', 0)
ON CONFLICT (id) DO NOTHING;
`

// Migrate creates the schema and the seed accounts. Every component of the
// domain runs it at startup, so it takes a lock to run one at a time.
func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7001)"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Get(ctx context.Context, id string) (Account, error) {
	var a Account
	err := s.pool.QueryRow(ctx, "SELECT id, name, balance FROM accounts WHERE id = $1", id).Scan(&a.ID, &a.Name, &a.Balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

func (s *Store) List(ctx context.Context) ([]Account, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, balance FROM accounts ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Account])
}

// Charge deducts the cost of a message from the balance of an account and
// returns the new balance. Charging the same message again changes nothing.
func (s *Store) Charge(ctx context.Context, accountID, messageID string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var balance int64
	err = tx.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1 FOR UPDATE", accountID).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}

	tag, err := tx.Exec(ctx,
		"INSERT INTO charges (message_id, account_id, amount) VALUES ($1, $2, $3) ON CONFLICT (message_id) DO NOTHING",
		messageID, accountID, MessageCost)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		// The message was already charged.
		return balance, nil
	}

	if balance < MessageCost {
		return balance, ErrInsufficientBalance
	}
	balance -= MessageCost
	if _, err := tx.Exec(ctx, "UPDATE accounts SET balance = $2 WHERE id = $1", accountID, balance); err != nil {
		return 0, err
	}
	return balance, tx.Commit(ctx)
}

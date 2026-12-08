package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
)

const (
	secretHMACKey         = "hmac_key"
	secretIngestTokenHash = "ingest_token_hash"
	hmacKeyBytes          = 32
)

// HMACKey returns the 32-byte pseudonym key, generating it with crypto/rand on first use.
func (s *Store) HMACKey(ctx context.Context) ([]byte, error) {
	fresh := make([]byte, hmacKeyBytes)
	if _, err := rand.Read(fresh); err != nil {
		return nil, fmt.Errorf("hmac key: %w", err)
	}
	if _, err := s.state.ExecContext(ctx,
		`INSERT INTO secrets (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`,
		secretHMACKey, fresh); err != nil {
		return nil, fmt.Errorf("hmac key: %w", mapErr(err))
	}
	key, err := s.secret(ctx, secretHMACKey)
	if err != nil {
		return nil, fmt.Errorf("hmac key: %w", err)
	}
	if len(key) != hmacKeyBytes {
		return nil, fmt.Errorf("hmac key: stored key has %d bytes, want %d", len(key), hmacKeyBytes)
	}
	return key, nil
}

// SetIngestTokenHash stores (or replaces) the SHA-256 of the ingest token.
func (s *Store) SetIngestTokenHash(ctx context.Context, hash [32]byte) error {
	if _, err := s.state.ExecContext(ctx,
		`INSERT INTO secrets (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`,
		secretIngestTokenHash, hash[:]); err != nil {
		return fmt.Errorf("set ingest token hash: %w", mapErr(err))
	}
	return nil
}

// CreateIngestTokenHash stores the SHA-256 of the ingest token only if none is stored yet.
// It is a single atomic statement, so of any number of concurrent callers exactly one succeeds;
// the others get ErrExists and leave the stored hash untouched.
func (s *Store) CreateIngestTokenHash(ctx context.Context, hash [32]byte) error {
	res, err := s.state.ExecContext(ctx,
		`INSERT INTO secrets (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`,
		secretIngestTokenHash, hash[:])
	if err != nil {
		return fmt.Errorf("create ingest token hash: %w", mapErr(err))
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("create ingest token hash: %w", err)
	}
	if inserted == 0 {
		return fmt.Errorf("create ingest token hash: %w", ErrExists)
	}
	return nil
}

// IngestTokenHash returns the stored token hash, or ErrNotFound if no token was created.
func (s *Store) IngestTokenHash(ctx context.Context) ([32]byte, error) {
	var hash [32]byte
	value, err := s.secret(ctx, secretIngestTokenHash)
	if err != nil {
		return hash, fmt.Errorf("ingest token hash: %w", err)
	}
	if len(value) != len(hash) {
		return hash, fmt.Errorf("ingest token hash: stored hash has %d bytes, want %d", len(value), len(hash))
	}
	copy(hash[:], value)
	return hash, nil
}

func (s *Store) secret(ctx context.Context, name string) ([]byte, error) {
	var value []byte
	err := s.state.QueryRowContext(ctx, `SELECT value FROM secrets WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return value, nil
}

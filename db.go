package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// All application instances share these tables in one PostgreSQL database.
func initDB(ctx context.Context, db *pgxpool.Pool) error {
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS users (
			id BIGSERIAL PRIMARY KEY,
			username TEXT UNIQUE NOT NULL,
			password_hash TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS files (
			code TEXT PRIMARY KEY,
			object_key TEXT UNIQUE NOT NULL,
			filename TEXT NOT NULL,
			size_bytes BIGINT NOT NULL,
			owner_id BIGINT NOT NULL REFERENCES users(id),
			is_public BOOLEAN NOT NULL,
			allowed_users TEXT[] NOT NULL DEFAULT '{}',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	} {
		if _, err := db.Exec(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

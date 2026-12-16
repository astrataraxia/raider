package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const maxAttempts = 3

type DB struct {
	path string
}

func NewDB(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("a database path is required")
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	return &DB{path: path}, nil
}

func (d *DB) Path() string {
	return d.path
}

func (d *DB) open(ctx context.Context) (*sql.DB, error) {
	db, err := sql.Open("sqlite", d.path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout = 5000; PRAGMA synchronous = NORMAL;"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (d *DB) withConn(ctx context.Context, fn func(conn *sql.DB) error) error {
	for attempt := 1; ; attempt++ {
		conn, err := d.open(ctx)
		if err == nil {
			err = fn(conn)
			_ = conn.Close()
		}
		if err == nil {
			return nil
		}
		if isLocked(err) && attempt < maxAttempts {
			timer := time.NewTimer(time.Duration(25*attempt) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		return err
	}
}

func (d *DB) Initialize(ctx context.Context) error {
	return d.withConn(ctx, func(conn *sql.DB) error {
		if _, err := conn.ExecContext(ctx, `
			PRAGMA auto_vacuum = INCREMENTAL;
			PRAGMA journal_mode = WAL;
			PRAGMA synchronous = NORMAL;
			PRAGMA busy_timeout = 5000;
		`); err != nil {
			return err
		}

		// Legacy schema guard for chat_day_counts
		rows, err := conn.QueryContext(ctx, "PRAGMA table_info(chat_day_counts);")
		if err != nil {
			return err
		}
		hasLegacySenderCol := false
		for rows.Next() {
			var cid int
			var name, typ string
			var notnull int
			var dflt sql.NullString
			var pk int
			if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
				_ = rows.Close()
				return err
			}
			if strings.EqualFold(name, "sender_channel_id") {
				hasLegacySenderCol = true
			}
		}
		_ = rows.Close()
		if hasLegacySenderCol {
			return errors.New("Legacy chat_day_counts schema detected. Run scripts/migrate_chat_counts.py before starting Raider.")
		}

		stmts := []string{
			`CREATE TABLE IF NOT EXISTS Favorites (
				Platform TEXT NOT NULL,
				channel_id TEXT NOT NULL,
				streamer_name TEXT NOT NULL,
				category TEXT NOT NULL DEFAULT '기본',
				created_at_utc TEXT NOT NULL,
				updated_at_utc TEXT NOT NULL,
				PRIMARY KEY (Platform, channel_id)
			);`,
			`CREATE TABLE IF NOT EXISTS chat_channels (
				id INTEGER PRIMARY KEY,
				channel_id TEXT NOT NULL UNIQUE
			);`,
			`CREATE TABLE IF NOT EXISTS chat_senders (
				id INTEGER PRIMARY KEY,
				sender_channel_id TEXT NOT NULL UNIQUE
			);`,
			`CREATE TABLE IF NOT EXISTS chat_day_counts (
				channel_id INTEGER NOT NULL,
				sender_id INTEGER NOT NULL,
				date_ymd INTEGER NOT NULL,
				count INTEGER NOT NULL,
				PRIMARY KEY (channel_id, sender_id, date_ymd)
			) WITHOUT ROWID;`,
			`CREATE INDEX IF NOT EXISTS idx_chat_day_counts_sender ON chat_day_counts (sender_id, date_ymd);`,
			`CREATE TABLE IF NOT EXISTS broadcast_days (
				channel_id TEXT NOT NULL,
				date_kst TEXT NOT NULL,
				PRIMARY KEY (channel_id, date_kst)
			);`,
			`CREATE TABLE IF NOT EXISTS tracked_viewers (
				sender_channel_id TEXT NOT NULL PRIMARY KEY,
				tracked_at_utc TEXT NOT NULL
			);`,
		}
		for _, s := range stmts {
			if _, err := conn.ExecContext(ctx, s); err != nil {
				return err
			}
		}

		// Migration: add category column if missing from older DB
		_, _ = conn.ExecContext(ctx, "ALTER TABLE favorites ADD COLUMN category TEXT NOT NULL DEFAULT '기본';")
		return nil
	})
}

func (d *DB) CheckWritable(ctx context.Context) error {
	return d.withConn(ctx, func(conn *sql.DB) error {
		var one int
		return conn.QueryRowContext(ctx, "SELECT 1;").Scan(&one)
	})
}

func isLocked(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		code := se.Code() & 0xff
		return code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED
	}
	return false
}

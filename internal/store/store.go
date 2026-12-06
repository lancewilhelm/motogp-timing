// Package store keeps synced timing data in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ParserVersion is stored with each session. Raising it makes the server
// reparse saved PDFs on start-up, without downloading anything again.
const ParserVersion = 1

type Store struct {
	DB *sql.DB
}

var migrations = []string{
	`CREATE TABLE events (
		id TEXT PRIMARY KEY,
		year INTEGER NOT NULL,
		code TEXT NOT NULL,
		name TEXT NOT NULL,
		sponsored_name TEXT,
		circuit TEXT,
		place TEXT,
		country TEXT,
		date_start TEXT,
		date_end TEXT,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX events_year_code ON events(year, code);

	CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		event_id TEXT NOT NULL REFERENCES events(id),
		class TEXT NOT NULL,
		key TEXT NOT NULL,
		type TEXT NOT NULL,
		number INTEGER,
		date TEXT,
		status TEXT,
		condition_json TEXT,
		analysis_url TEXT,
		has_analysis INTEGER NOT NULL DEFAULT 0,
		mismatches_json TEXT,
		parser_version INTEGER NOT NULL DEFAULT 0,
		synced_at TEXT
	);
	CREATE INDEX sessions_event_class ON sessions(event_id, class);

	CREATE TABLE results (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		rider_number INTEGER NOT NULL,
		rider_name TEXT NOT NULL,
		country TEXT,
		team TEXT,
		constructor TEXT,
		position INTEGER,
		status TEXT,
		total_laps INTEGER,
		time TEXT,
		gap_first TEXT,
		points REAL,
		best_lap TEXT,
		PRIMARY KEY (session_id, rider_number)
	);

	CREATE TABLE laps (
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		seq INTEGER NOT NULL,
		rider_number INTEGER NOT NULL,
		lap INTEGER NOT NULL,
		run INTEGER,
		time_ms INTEGER NOT NULL,
		t1_ms INTEGER, t2_ms INTEGER, t3_ms INTEGER, t4_ms INTEGER,
		top_speed REAL,
		cancelled INTEGER NOT NULL,
		pit INTEGER NOT NULL,
		front_tyre TEXT,
		rear_tyre TEXT,
		PRIMARY KEY (session_id, seq)
	);
	CREATE INDEX laps_rider ON laps(session_id, rider_number);`,
}

// Open opens (and migrates) the database in dataDir.
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dataDir, "motogp-timing.sqlite") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{DB: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.DB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func nullable[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

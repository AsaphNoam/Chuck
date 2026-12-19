package state

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Store owns the SQLite state database.
type Store struct {
	db      *sql.DB
	history *sql.DB
	// receipts is a separate read-only connection for prompt visibility,
	// which transcript readers consult while another connection may hold a
	// write transaction (TS-01.R54).
	receipts *sql.DB
	home     string
	// scheduleZone is the zone schedule due times were last rebased to.
	scheduleZone atomic.Pointer[time.Location]
}

// Open opens home/state.db, enables WAL and foreign keys, applies migrations,
// and returns the typed state store. The home directory is created if absent.
func Open(home string) (*Store, error) {
	if home == "" {
		return nil, fmt.Errorf("state: home is empty")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("state: create home: %w", err)
	}

	dbPath := filepath.Join(home, "state.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("state: open db: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		db.Close()
		return nil, fmt.Errorf("state: enable wal: %w", err)
	}
	if _, err := db.Exec(`PRAGMA synchronous=NORMAL`); err != nil {
		db.Close()
		return nil, fmt.Errorf("state: set synchronous normal: %w", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		db.Close()
		return nil, fmt.Errorf("state: enable foreign keys: %w", err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		db.Close()
		return nil, fmt.Errorf("state: set busy timeout: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	// SQLite creates the db (and its -wal/-shm siblings, which inherit the db's
	// mode) umask-relative; the state holds transcripts/commands/tokens, so make
	// it owner-only regardless of umask or the perms an older build left behind.
	if err := os.Chmod(dbPath, 0o600); err != nil {
		db.Close()
		return nil, fmt.Errorf("state: chmod db: %w", err)
	}

	absolutePath, err := filepath.Abs(dbPath)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("state: resolve history db path: %w", err)
	}
	historyURI := url.URL{Scheme: "file", Path: absolutePath, RawQuery: "mode=ro&_busy_timeout=2000"}
	history, err := sql.Open("sqlite3", historyURI.String())
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("state: open history db: %w", err)
	}
	history.SetMaxOpenConns(1)
	if err := history.Ping(); err != nil {
		history.Close()
		db.Close()
		return nil, fmt.Errorf("state: connect history db: %w", err)
	}
	receipts, err := sql.Open("sqlite3", historyURI.String())
	if err != nil {
		history.Close()
		db.Close()
		return nil, fmt.Errorf("state: open receipt reader: %w", err)
	}
	receipts.SetMaxOpenConns(2)
	return &Store{db: db, history: history, receipts: receipts, home: home}, nil
}

// Close closes both database handles.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return errors.Join(s.receipts.Close(), s.history.Close(), s.db.Close())
}

// DB exposes the underlying database for later phases and narrow tests.
func (s *Store) DB() *sql.DB {
	return s.db
}

// HistoryDB exposes the read-only connection for retained-history scans.
func (s *Store) HistoryDB() *sql.DB {
	return s.history
}

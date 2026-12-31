// Copyright 2026 Simone Vellei
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package ticket stores short-lived tickets shared by several coding agents
// on one machine. Terms are defined in GLOSSARY.md and rules in docs/SPEC.md.
package ticket

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// AUTOINCREMENT, unlike a plain primary key, never reuses the id of a deleted row.
const schema = `
CREATE TABLE IF NOT EXISTS boards (
	name TEXT PRIMARY KEY
);
CREATE TABLE IF NOT EXISTS tickets (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	board      TEXT NOT NULL REFERENCES boards(name) ON DELETE CASCADE,
	title      TEXT NOT NULL,
	body       TEXT NOT NULL,
	claimed_by TEXT,
	resolution TEXT,
	created_at DATETIME NOT NULL,
	updated_at DATETIME NOT NULL,
	closed_at  DATETIME
);
CREATE INDEX IF NOT EXISTS tickets_board ON tickets(board);
CREATE TABLE IF NOT EXISTS blockers (
	ticket_id  INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	blocker_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
	PRIMARY KEY (ticket_id, blocker_id)
);
CREATE INDEX IF NOT EXISTS blockers_blocker ON blockers(blocker_id);
`

// Store gives access to the Boards and Tickets of one repo. It is safe for
// concurrent use, also by other processes that opened the same file.
type Store struct {
	db   *sql.DB
	path string
}

// DefaultPath returns the database path shared by all worktrees of the git
// repo that contains the current directory. It fails outside a git repo.
func DefaultPath() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--git-common-dir").Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = errors.New(strings.TrimSpace(string(exit.Stderr)))
		}

		return "", fmt.Errorf("no default database, pass a path explicitly: %w", err)
	}
	// Git may answer with a path relative to the current directory.
	return filepath.Abs(filepath.Join(strings.TrimRight(string(out), "\r\n"), "shortribs.db"))
}

// Open opens the database file at path, creating it if needed.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is required")
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	dsn := url.URL{
		Scheme:   "file",
		Path:     abs,
		RawQuery: "_txlock=immediate&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)",
	}

	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}

	s := &Store{db, abs}

	err = s.tx(context.Background(), func(tx *sql.Tx) error {
		_, execErr := tx.Exec(schema)
		return execErr
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", abs, err)
	}

	return s, nil
}

// Path returns the absolute path of the database file.
func (s *Store) Path() string { return s.path }

// Close closes the database file.
func (s *Store) Close() error { return s.db.Close() }

// tx runs fn in one immediate transaction, so what fn reads cannot change
// before it writes.
// shortcut: reads take the write lock too, use WAL and deferred reads if contention ever shows.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err = fn(tx); err != nil {
		return err
	}

	return tx.Commit()
}

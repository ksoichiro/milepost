// Package store owns the SQLite database. Only the server process opens it.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// Sentinel errors. Callers wrap them with fmt.Errorf("%w: ...") and the
// server maps them to 403, 404, 409, 422 and 503.
var (
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("conflict")
	ErrInvalid   = errors.New("invalid")
	ErrForbidden = errors.New("forbidden")
	// ErrUnavailable means that the machine that would have to answer cannot
	// be reached now.
	ErrUnavailable = errors.New("unavailable")
	// ErrRunnerFull means that an automatic start has to wait for a session on
	// its runner to stop working. Nothing was changed.
	ErrRunnerFull = errors.New("the runner has no free slot")
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store is the single owner of the SQLite database.
type Store struct {
	db *sql.DB
	// writeMu serializes writers so SQLite never sees concurrent write
	// transactions from this process.
	writeMu sync.Mutex
	// notifier is called after a write commits when an agent session's badge
	// moves to one that needs the owner. Set it before serving requests.
	notifier func(model.AgentAttention)
	// refineNotifier is called after a write commits that ends a refinement.
	refineNotifier func(model.RefineFinished)
	// git computes the merge state of recorded branches when a task is read.
	git gitstate.Evaluator
	// gitSource names the machine that has a project's repository when it is
	// not this one.
	gitSource GitSource
	// runners is the in-memory part of the runner job queue.
	runners runnerState
	// mergedSHAs keeps the merges that the project list counts.
	mergedSHAs mergedSHAsCache
}

// SetGitState replaces the evaluator that reads the merge state of recorded
// branches. Tests use it to avoid running git. Set it before serving requests.
func (s *Store) SetGitState(e gitstate.Evaluator) { s.git = e }

// GitSource says what reads a project's repository and where it is there.
// repoPath is the path on the server. A nil evaluator stands for the server's
// own git.
type GitSource func(ctx context.Context, projectID, repoPath string) (gitstate.Evaluator, string, error)

// SetGitSource lets projects have their repository on another machine. Set it
// before serving requests.
func (s *Store) SetGitSource(f GitSource) { s.gitSource = f }

// incidentalGitWait bounds the git reads of a screen that is about something
// else, when they go to another machine.
const incidentalGitWait = 5 * time.Second

// repository is a project's repository and what reads it.
type repository struct {
	git    gitstate.Evaluator
	path   string
	remote bool
}

// incidental bounds a read that the caller can do without.
func (r repository) incidental(ctx context.Context) (context.Context, context.CancelFunc) {
	if r.remote {
		return context.WithTimeout(ctx, incidentalGitWait)
	}
	return ctx, func() {}
}

// repositoryOf finds the repository of a project. It must run outside of any
// transaction.
func (s *Store) repositoryOf(ctx context.Context, projectID string, repoPath *string) (repository, error) {
	r := repository{git: s.git}
	if repoPath != nil {
		r.path = *repoPath
	}
	if s.gitSource == nil {
		return r, nil
	}
	e, path, err := s.gitSource(ctx, projectID, r.path)
	if err != nil {
		return r, err
	}
	if e != nil {
		r.git, r.path, r.remote = e, path, true
	}
	return r, nil
}

// SetAgentNotifier registers fn to be called once per badge transition to
// needs_you, your_turn or failed, and for events sent with NotifyAgent such as
// the end of a background job. fn runs after the commit and outside writeMu,
// so it may read the store, but it must not block.
func (s *Store) SetAgentNotifier(fn func(model.AgentAttention)) { s.notifier = fn }

// SetRefineNotifier registers fn to be called once per refinement that reaches
// its final state (succeeded, failed or interrupted). Like the agent notifier
// it runs after the commit and outside writeMu, and it must not block.
func (s *Store) SetRefineNotifier(fn func(model.RefineFinished)) { s.refineNotifier = fn }

// openDB creates the parent directory and opens the database at path with the
// required pragmas, without migrating it.
func openDB(ctx context.Context, path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	// Pragmas go in the DSN so that every pooled connection gets them.
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	// writeMu does not cover other processes, and Litestream takes the write
	// lock now and then. A transaction that has read before it writes then fails
	// at once with SQLITE_BUSY, because busy_timeout does not apply to it. Taking
	// the lock at the start makes it wait. Read-only transactions are exempt.
	q.Add("_txlock", "immediate")
	dsn := "file:" + path + "?" + q.Encode()

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return db, nil
}

// Open creates the parent directory, opens the database at path with the
// required pragmas and applies all pending migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := openDB(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, git: gitstate.Git{}}, nil
}

// OpenAt works like Open but stops at the migration with the given number. It
// is for tools that build a database an update then has to migrate.
func OpenAt(ctx context.Context, path string, version int64) (*Store, error) {
	db, err := openDB(ctx, path)
	if err != nil {
		return nil, err
	}
	provider, err := newMigrationProvider(db)
	if err == nil {
		_, err = provider.UpTo(ctx, version)
	}
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply migrations up to %d: %w", version, err)
	}
	return &Store{db: db, git: gitstate.Git{}}, nil
}

func newMigrationProvider(db *sql.DB) (*goose.Provider, error) {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("migrations fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub, goose.WithGoMigrations(goMigrations...))
	if err != nil {
		return nil, fmt.Errorf("create migration provider: %w", err)
	}
	return provider, nil
}

func migrate(ctx context.Context, db *sql.DB, path string) error {
	provider, err := newMigrationProvider(db)
	if err != nil {
		return err
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("check for pending migrations: %w", err)
	}
	if pending {
		markMigration(path)
	}
	// Also without a pending one: a killed server may have left its marker.
	defer func() { _ = os.Remove(migrationMarker(path)) }()
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB returns the underlying handle. It is meant for tests only.
func (s *Store) DB() *sql.DB { return s.db }

// withTx runs fn in a write transaction while holding the write mutex. It
// rolls back when fn returns an error or panics, and commits otherwise.
func (s *Store) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// When ctx is canceled, database/sql rolls back on its own goroutine and
	// tx.Rollback returns without waiting for it. SQLite would still be locked
	// for the next writer. Closing the connection waits until the transaction
	// has ended.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return runTx(ctx, conn, nil, fn)
}

// readTx runs fn in a transaction without taking the write mutex or the write
// lock of SQLite. It does not prevent writes: modernc.org/sqlite uses
// sql.TxOptions.ReadOnly only to leave out the _txlock mode, and PRAGMA
// query_only is per connection so it would leak onto the pool. Callers must
// perform writes only through withTx.
func (s *Store) readTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return runTx(ctx, s.db, &sql.TxOptions{ReadOnly: true}, fn)
}

// txBeginner is a *sql.DB or a *sql.Conn.
type txBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func runTx(ctx context.Context, db txBeginner, opts *sql.TxOptions, fn func(*sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

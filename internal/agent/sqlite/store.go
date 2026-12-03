// Package sqlite owns the foundation's state.db connection and forward migrations.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/z-chenhao/assistant/internal/agent"
	artifactsqlite "github.com/z-chenhao/assistant/internal/artifact/sqlite"
	"github.com/z-chenhao/assistant/internal/event"
	eventsqlite "github.com/z-chenhao/assistant/internal/event/sqlite"
	llmsqlite "github.com/z-chenhao/assistant/internal/llm/sqlite"
	inspectionsqlite "github.com/z-chenhao/assistant/internal/observability/sqlite"
	"github.com/z-chenhao/assistant/internal/rsi"
	rsistore "github.com/z-chenhao/assistant/internal/rsi/sqlite"
	tasksqlite "github.com/z-chenhao/assistant/internal/task/sqlite"
	sqlitedriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type Store struct {
	pluginCatalog       atomic.Pointer[rsi.Catalog]
	runtimeOwner        atomic.Pointer[string]
	legacyCostEstimator agent.LegacyReferenceEstimator
	inspector           *inspectionsqlite.Inspector
	taskReader          *tasksqlite.Reader
	dispatches          *inspectionsqlite.Recorder
	scheduler           atomic.Pointer[agent.SchedulerLimits]
	githubScopes        atomic.Pointer[gitHubScopeSet]
	nextRun             *sql.Stmt
	activeRun           *sql.Stmt
	loadRun             *sql.Stmt
	stateClaimFence     *sql.Stmt
	db                  *sql.DB
	reader              *sql.DB
	path                string
	codeRoot            string
	artifacts           *artifactsqlite.Store
	// MainBoundary is explicit fault injection; production composition leaves it nil.
	MainBoundary func(string)
}

func SchemaVersion() int { return len(migrations) }

func (s *Store) boundary(name string) {
	if s.MainBoundary != nil {
		s.MainBoundary(name)
	}
}

func Open(ctx context.Context, dataRoot string) (*Store, error) {
	if !filepath.IsAbs(dataRoot) {
		return nil, errors.New("database data root must be absolute")
	}
	if err := os.MkdirAll(dataRoot, 0700); err != nil {
		return nil, fmt.Errorf("create data root: %w", err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(dataRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve database data root: %w", err)
	}
	path := filepath.Join(dataRoot, "state.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open state database file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	// DSN settings apply to every connection, including replacements.
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := connect(ctx, db); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := migrate(ctx, db, migrations); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	s := &Store{db: db, path: path, codeRoot: canonicalRoot + ".task-code"}
	if err := s.bootstrap(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	var owner string
	if e := db.QueryRowContext(ctx, `SELECT user_id FROM runtime_owner WHERE singleton=1`).Scan(&owner); e == nil {
		s.runtimeOwner.Store(&owner)
	} else if e != sql.ErrNoRows {
		return nil, errors.Join(e, db.Close())
	}
	// These fixed scheduling scans are frequent while Workers are held. Let
	// database/sql own their lifetime and reprepare on connection replacement.
	// DB.Close closes both statements, including on a later startup failure.
	if s.nextRun, err = db.PrepareContext(ctx, nextRunSQL); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if s.activeRun, err = db.PrepareContext(ctx, activeRunSQL); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if s.stateClaimFence, err = db.PrepareContext(ctx, claimFenceSQL); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if _, err := s.Diagnostics(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	s.artifacts, err = artifactsqlite.New(db, dataRoot)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	s.artifacts.Boundary = s.boundary
	if _, err = s.artifacts.Recover(ctx); err != nil {
		return nil, errors.Join(err, s.artifacts.Close(), db.Close())
	}
	s.inspector, err = inspectionsqlite.Open(path)
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	s.taskReader, err = tasksqlite.Open(path)
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	s.dispatches = inspectionsqlite.NewRecorder(path)
	ru := url.URL{Scheme: "file", Path: path}
	rq := ru.Query()
	rq.Set("mode", "ro")
	rq.Add("_pragma", "busy_timeout(5000)")
	rq.Add("_pragma", "query_only(1)")
	ru.RawQuery = rq.Encode()
	if reader, rErr := sql.Open("sqlite", ru.String()); rErr == nil {
		reader.SetMaxOpenConns(4)
		if connect(ctx, reader) == nil {
			s.reader = reader
		} else {
			_ = reader.Close()
		}
	}
	readPool := s.reader
	if readPool == nil {
		readPool = s.db
	}
	if s.loadRun, err = readPool.PrepareContext(ctx, loadRunSQL); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// Concurrent first-open journal-mode changes can return SQLITE_BUSY without
// invoking SQLite's busy handler. Retry only connection initialization, whose
// PRAGMAs are idempotent; never replay migration/commit errors here.
func connect(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		err := db.PingContext(ctx)
		if err == nil {
			return nil
		}
		if !isSQLiteBusy(err) {
			return fmt.Errorf("initialize SQLite connection: %w", err)
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("initialize SQLite connection: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func isSQLiteBusy(err error) bool {
	var sqliteErr *sqlitedriver.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

// The immediate transaction serializes the version check and all DDL, including
// across processes. Failure leaves both schema and user_version unchanged.
func migrate(ctx context.Context, db *sql.DB, scripts []string) error {
	tx, err := db.BeginTx(ctx, nil)
	// Another process can still be applying the first-open schema when one
	// busy_timeout elapses. Allow two more lock acquisitions before any DDL.
	for retry := 0; retry < 2 && isSQLiteBusy(err) && ctx.Err() == nil; retry++ {
		tx, err = db.BeginTx(ctx, nil)
	}
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(scripts) {
		return fmt.Errorf("unsupported database schema version %d (maximum %d)", version, len(scripts))
	}
	if version == 0 && len(scripts) >= freshSchemaVersion {
		if !strings.HasPrefix(freshSchemaSQL, freshSchemaHeader(scripts[:freshSchemaVersion])) {
			return errors.New("empty database schema does not match migration history")
		}
		// The generated schema and startup rows match the historical scripts.
		// This avoids reparsing the schema after each historical ALTER.
		// Keep creation, version and any later migration in this transaction.
		if _, err := tx.ExecContext(ctx, freshSchemaSQL); err != nil {
			return fmt.Errorf("create empty schema: %w", err)
		}
		version = freshSchemaVersion
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			return err
		}
	}
	for i := version; i < len(scripts); i++ {
		script, err := adoptSemantic47(ctx, tx, version, i, scripts)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, script); err != nil {
			return fmt.Errorf("apply migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

func (s *Store) bootstrap(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM agent_config").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("create agent identity: %w", err)
		}
		now := time.Now().UTC().UnixMicro()
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_config
			(singleton, agent_id, active_model_profile_id, setup_status, config_version, created_at, updated_at)
			VALUES (1, ?, NULL, 'setup_required', 1, ?, ?)`, id.String(), now, now)
		if err != nil {
			return fmt.Errorf("initialize agent configuration: %w", err)
		}
		e, err := event.New("/steward/agents/"+id.String(), "ai.steward.agent.initialized.v1", id.String(), map[string]any{"agent_id": id.String(), "config_version": 1})
		if err != nil {
			return err
		}
		if err := eventsqlite.Enqueue(ctx, tx, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Diagnostics(ctx context.Context) (agent.Diagnostics, error) {
	d := agent.Diagnostics{SchemaVersion: len(migrations), StateDatabase: s.path}
	err := s.db.QueryRowContext(ctx, `SELECT agent_id, active_model_profile_id, setup_status, config_version
		FROM agent_config WHERE singleton = 1`).Scan(&d.AgentID, &d.ActiveModelProfileID, &d.Readiness, &d.ConfigVersion)
	if err != nil {
		return agent.Diagnostics{}, fmt.Errorf("read agent configuration: %w", err)
	}
	if d.ActiveModelProfileID != nil {
		p, err := s.Models().Profile(ctx, *d.ActiveModelProfileID)
		if err != nil || p.Status != "ready" || p.VerifiedAt == nil {
			d.Readiness = agent.Degraded
		}
	}
	return d, nil
}

func (s *Store) Close() error {
	if s.dispatches != nil {
		_ = s.dispatches.Close()
	}
	var inspectionErr error
	if s.taskReader != nil {
		inspectionErr = s.taskReader.Close()
	}
	if s.inspector != nil {
		inspectionErr = errors.Join(inspectionErr, s.inspector.Close())
	}
	if s.reader != nil {
		inspectionErr = errors.Join(inspectionErr, s.reader.Close())
	}
	if s.artifacts != nil {
		return errors.Join(inspectionErr, s.artifacts.Close(), s.db.Close())
	}
	return errors.Join(inspectionErr, s.db.Close())
}
func (s *Store) Artifacts() *artifactsqlite.Store { return s.artifacts }

// Events shares the domain state.db connection and its lifecycle.
func (s *Store) Events() *eventsqlite.Store { return eventsqlite.New(s.db) }

// Models shares state.db, including its migration and transaction lifecycle.
func (s *Store) Models() *llmsqlite.Store { return llmsqlite.New(s.db) }

// Transaction is the domain write boundary. Enqueue events using its tx before
// returning. Commit/rollback errors are not automatically retried.
func (s *Store) Transaction(ctx context.Context, write func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ReadTransaction executes a consistent read-only snapshot without contending
// on the single BEGIN IMMEDIATE writer connection.
func (s *Store) ReadTransaction(ctx context.Context, read func(*sql.Tx) error) error {
	db := s.reader
	if db == nil {
		db = s.db
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return read(tx)
}

// Plugins shares the authoritative Host connection; it never opens a second state writer.
func (s *Store) Plugins() *rsistore.Store { return &rsistore.Store{DB: s.db} }

// DataRoot is the canonical Host-owned data directory, not a plugin path input.
func (s *Store) DataRoot() string { return filepath.Dir(s.path) }

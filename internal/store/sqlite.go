// Package store owns the private state directory and the SQLite coordinator.
// A transaction never spans a provider call.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	_ "modernc.org/sqlite"
)

var (
	ErrConflict = errors.New("revision_conflict: план или входы изменились, выполните plan --explain заново")
	ErrBudget   = errors.New("budget")
	ErrMissing  = errors.New("unknown run or plan")
)

type DB struct {
	db   *sql.DB
	root string
	now  func() time.Time
}
type Metadata struct {
	HostTaskSHA256                  string `json:",omitempty"`
	Project, ConfigPath, ReviewType string
	Simulation, HostSummary         bool
}
type Action struct {
	Config                                                        config.Config
	Meta                                                          Metadata
	Timeout                                                       time.Duration
	ID, Request, Command, Project, Digest, Plan, Checksum, Budget string
	Limit                                                         int
}
type State struct {
	Meta      Metadata        `json:"-"`
	Failure   int             `json:"-"`
	ID        string          `json:"run_id"`
	Request   string          `json:"request_id"`
	Plan      string          `json:"plan_id"`
	State     string          `json:"state"`
	Started   time.Time       `json:"started_at"`
	Result    json.RawMessage `json:"result,omitempty"`
	Cancelled bool            `json:"cancelled"`
}

const migration = `
CREATE TABLE IF NOT EXISTS runs(id TEXT PRIMARY KEY, request TEXT NOT NULL, plan TEXT, state TEXT, started DATETIME, result BLOB, cancelled INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS reservations(request TEXT PRIMARY KEY, project TEXT, command TEXT, digest TEXT, run TEXT REFERENCES runs(id));
CREATE TABLE IF NOT EXISTS budgets(id TEXT PRIMARY KEY, max_calls INTEGER, spent INTEGER DEFAULT 0);
CREATE TABLE IF NOT EXISTS plans(id TEXT PRIMARY KEY, parent TEXT, budget TEXT REFERENCES budgets(id), checksum TEXT, data BLOB, state TEXT, run TEXT);
CREATE TABLE IF NOT EXISTS jobs(run TEXT, id TEXT, attempt INTEGER, data BLOB, PRIMARY KEY(run,id,attempt));
CREATE TABLE IF NOT EXISTS events(seq INTEGER PRIMARY KEY AUTOINCREMENT, at DATETIME, run TEXT, job TEXT, kind TEXT, summary TEXT);
CREATE TABLE IF NOT EXISTS stages(run TEXT, job TEXT, result BLOB, PRIMARY KEY(run,job));
CREATE TABLE IF NOT EXISTS approvals(project TEXT, ref TEXT, digest TEXT, body TEXT, author TEXT, at DATETIME, PRIMARY KEY(project,ref,digest));
`

const migration2 = `
CREATE TABLE IF NOT EXISTS run_meta(run TEXT PRIMARY KEY REFERENCES runs(id), owner INTEGER, pid INTEGER, expires INTEGER, data BLOB, failure INTEGER DEFAULT 0);
PRAGMA user_version=2;`

func Dir() (string, error) {
	root := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("state: no home")
		}
		root = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(root, "taskcheck"), nil
}
func privateDir(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	fi, err := os.Lstat(root)
	if err != nil || !fi.IsDir() || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Getuid() || fi.Mode().Perm()&0077 != 0 {
		return errors.New("state: expected private directory")
	}
	return nil
}
func Open(root string, now func() time.Time) (*DB, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("state: absolute directory required")
	}
	if err := privateDir(root); err != nil {
		return nil, err
	}
	file := filepath.Join(root, "state.sqlite")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Getuid() || fi.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state: expected private database")
	}
	u := url.URL{Scheme: "file", Path: file, RawQuery: "_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	err = db.QueryRow("PRAGMA user_version").Scan(&version)
	if err == nil {
		switch version {
		case 0:
			_, err = db.Exec(migration + migration2 + migration3)
		case 1:
			_, err = db.Exec(migration2 + migration3)
		case 2:
			_, err = db.Exec(migration3)
		case 3:
		default:
			err = errors.New("unsupported: state schema")
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db, root, now}, nil
}
func (s *DB) Close() error { return s.db.Close() }
func (s *DB) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *DB) event(tx *sql.Tx, id, job, kind, summary string) error {
	_, err := tx.Exec("INSERT INTO events(at,run,job,kind,summary) VALUES(?,?,?,?,?)", s.now().UTC(), id, job, kind, summary)
	return err
}
func (s *DB) Load(ctx context.Context, id, key string) (State, error) {
	var r State
	q := "SELECT id,request,plan,state,started,result,cancelled FROM runs WHERE id=?"
	if key != "" {
		q = "SELECT id,request,plan,state,started,result,cancelled FROM runs WHERE id=(SELECT run FROM reservations WHERE request=?)"
		id = key
	}
	var data []byte
	err := s.db.QueryRowContext(ctx, q, id).Scan(&r.ID, &r.Request, &r.Plan, &r.State, &r.Started, &data, &r.Cancelled)
	r.Result = data
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMissing
	}
	if err != nil {
		return r, err
	}
	var owner, pid int
	var expires int64
	err = s.db.QueryRowContext(ctx, "SELECT owner,pid,expires,data,failure FROM run_meta WHERE run=?", r.ID).Scan(&owner, &pid, &expires, &data, &r.Failure)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil // M1 had no run_meta.
	}
	if err != nil {
		return r, err
	}
	if owner != os.Getuid() {
		return State{}, ErrMissing
	}
	if err = json.Unmarshal(data, &r.Meta); err != nil {
		return r, err
	}
	if expires > 0 && s.now().Unix() >= expires && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) && r.State != "finished" && r.State != "failed" && r.State != "interrupted" {
		if _, err = s.db.ExecContext(ctx, "UPDATE runs SET state='interrupted' WHERE id=? AND state=?", r.ID, r.State); err != nil {
			return r, err
		}
		return s.Load(ctx, r.ID, "")
	}
	return r, err
}

// Lookup lets a retry return the original result even if the current Git
// reference or executable can no longer be resolved. Reserve repeats this
// check under the write transaction to serialize concurrent first deliveries.
func (s *DB) Lookup(ctx context.Context, a Action) (string, error) {
	var project, cmd, digest, id string
	err := s.db.QueryRowContext(ctx, "SELECT project,command,digest,run FROM reservations WHERE request=?", a.Request).Scan(&project, &cmd, &digest, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if project != a.Project || cmd != a.Command || digest != a.Digest {
		return "", ErrConflict
	}
	return id, nil
}

func (s *DB) Reserve(ctx context.Context, a Action) (string, bool, error) {
	id, replay := a.ID, false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var project, cmd, digest string
		err := tx.QueryRow("SELECT project,command,digest,run FROM reservations WHERE request=?", a.Request).Scan(&project, &cmd, &digest, &id)
		if err == nil {
			if project != a.Project || cmd != a.Command || digest != a.Digest {
				return ErrConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if a.Checksum != "" {
			var state, hash, run string
			err = tx.QueryRow("SELECT state,checksum,run FROM plans WHERE id=?", a.Plan).Scan(&state, &hash, &run)
			if err != nil {
				return err
			}
			if hash != a.Checksum || state == "superseded" {
				return ErrConflict
			}
			if state == "started" {
				if a.Command != "review" {
					return ErrConflict
				}
				id, replay = run, true
			} else if a.Command == "review" {
				if _, err = tx.Exec("UPDATE plans SET state='started',run=? WHERE id=?", id, a.Plan); err != nil {
					return err
				}
			}
		}
		if !replay {
			if _, err = tx.Exec("INSERT INTO runs(id,request,plan,state,started) VALUES(?,?,?,'preparing',?)", id, a.Request, a.Plan, s.now().UTC()); err != nil {
				return err
			}
			meta, err := json.Marshal(a.Meta)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT INTO run_meta(run,owner,pid,expires,data) VALUES(?,?,?,?,?)", id, os.Getuid(), os.Getpid(), s.now().Add(time.Minute).Unix(), meta); err != nil {
				return err
			}
			if a.Checksum == "" {
				if err = s.startBudget(tx, a); err != nil {
					return err
				}
				if _, err = tx.Exec("INSERT INTO budgets(id,max_calls) VALUES(?,?)", a.Budget, a.Limit); err != nil {
					return err
				}
			}
			if err = s.event(tx, id, "", "preparing", a.Command); err != nil {
				return err
			}
		}
		_, err = tx.Exec("INSERT INTO reservations VALUES(?,?,?,?,?)", a.Request, a.Project, a.Command, a.Digest, id)
		return err
	})
	return id, replay, err
}

func (s *DB) SavePlan(ctx context.Context, id string, p domain.Plan, data []byte, start bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if p.Parent != nil {
			res, err := tx.Exec("UPDATE plans SET state='superseded' WHERE id=? AND state='active' AND budget=?", *p.Parent, p.Budget)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrConflict
			}
		}
		state, run := "active", ""
		if start {
			state, run = "started", id
		}
		if _, err := tx.Exec("INSERT INTO plans VALUES(?,?,?,?,?,?,?)", p.ID, p.Parent, p.Budget, domain.Digest(data), data, state, run); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE runs SET plan=? WHERE id=?", p.ID, id); err != nil {
			return err
		}
		return s.event(tx, id, "", "plan_saved", p.ID)
	})
}
func (s *DB) Plan(ctx context.Context, id string) ([]byte, string, error) {
	var data []byte
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT data,checksum FROM plans WHERE id=?", id).Scan(&data, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrMissing
	}
	if err == nil && hash != domain.Digest(data) {
		return nil, "", ErrConflict
	}
	return data, hash, err
}
func (s *DB) Fail(ctx context.Context, id, stage string, code int) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE run_meta SET failure=? WHERE run=?", code, id); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE runs SET state=? WHERE id=?", stage, id); err != nil {
			return err
		}
		return s.event(tx, id, "", stage, "")
	})
}

func (s *DB) SetState(ctx context.Context, id, state string, result []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE runs SET state=?,result=? WHERE id=? AND cancelled=0", state, result, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return context.Canceled
		}
		return s.event(tx, id, "", state, "")
	})
}
func (s *DB) Cancel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE runs SET cancelled=1 WHERE id=? AND state NOT IN ('failed','finished','interrupted') AND EXISTS (SELECT 1 FROM run_meta WHERE run=? AND owner=?)", id, id, os.Getuid())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = s.Load(ctx, id, "")
	}
	return err
}
func (s *DB) Usage(ctx context.Context, budget string) (domain.Usage, error) {
	var u domain.Usage
	err := s.db.QueryRowContext(ctx, "SELECT max_calls,spent,max_calls-spent FROM budgets WHERE id=?", budget).Scan(&u.Max, &u.Calls, &u.Remaining)
	if err != nil {
		return u, err
	}
	if u.Calls > 0 {
		err = s.db.QueryRowContext(ctx, `SELECT CASE WHEN count(tokens)=? THEN sum(tokens) END, CASE WHEN count(estimate)=? THEN sum(estimate) END FROM debits WHERE budget=?`, u.Calls, u.Calls, budget).Scan(&u.Tokens, &u.EstimatedCost)
	}
	return u, err
}

// A running attempt and its debit are committed together, before dispatch.
func (s *DB) Job(ctx context.Context, id, budget string, j domain.Job) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if j.Status == "running" {
			var cancelled bool
			if err := tx.QueryRow("SELECT cancelled FROM runs WHERE id=?", id).Scan(&cancelled); err != nil {
				return err
			}
			if cancelled {
				return context.Canceled
			}
			var status string
			if err := tx.QueryRow("SELECT json_extract(data,'$.status') FROM jobs WHERE run=? AND id=? AND attempt=?", id, j.ID, j.Attempts).Scan(&status); err != nil {
				return err
			}
			if status != "queued" {
				return ErrConflict
			}
			if err := s.debit(tx, budget, id, j); err != nil {
				return err
			}
			res, err := tx.Exec("UPDATE budgets SET spent=spent+1 WHERE id=? AND spent<max_calls", budget)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrBudget
			}
		}
		if j.Usage > 0 && j.Status != "running" {
			if _, err := tx.Exec("UPDATE debits SET estimate=?,tokens=? WHERE run=? AND job=? AND attempt=?", j.EstimatedCost, j.Tokens, id, j.ID, j.Attempts); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(j)
		if err != nil {
			return err
		}
		sqlText := "INSERT INTO jobs VALUES(?,?,?,?)"
		if j.Status != "queued" {
			sqlText += " ON CONFLICT(run,id,attempt) DO UPDATE SET data=excluded.data"
		}
		if _, err = tx.Exec(sqlText, id, j.ID, j.Attempts, raw); err != nil {
			return err
		}
		return s.event(tx, id, j.ID, j.Status, j.Error)
	})
}
func (s *DB) Jobs(ctx context.Context, id string) ([]domain.Job, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT data FROM jobs WHERE run=? ORDER BY id,attempt", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []domain.Job{}
	for rows.Next() {
		var data []byte
		var j domain.Job
		if err = rows.Scan(&data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &j); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
func (s *DB) Approve(ctx context.Context, project, ref, digest, body, author string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO approvals VALUES(?,?,?,?,?,?)", project, ref, digest, body, author, s.now().UTC())
	return err
}
func (s *DB) Approved(ctx context.Context, project, ref string) (string, string, error) {
	var body, digest string
	err := s.db.QueryRowContext(ctx, "SELECT body,digest FROM approvals WHERE project=? AND ref=? ORDER BY rowid DESC LIMIT 1", project, ref).Scan(&body, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return body, digest, err
}

func (s *DB) Artifacts(id string, files map[string][]byte) error {
	if !filepath.IsLocal(id) || filepath.Base(id) != id {
		return fmt.Errorf("invalid run id")
	}
	root := filepath.Join(s.root, "runs", id)
	for _, dir := range []string{filepath.Dir(root), root, filepath.Join(root, "jobs"), filepath.Join(root, "evidence")} {
		if err := privateDir(dir); err != nil {
			return err
		}
	}
	for name, data := range files {
		if !filepath.IsLocal(name) {
			return errors.New("invalid artifact path")
		}
		dest := filepath.Join(root, name)
		f, err := os.CreateTemp(filepath.Dir(dest), ".pending-")
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		err = errors.Join(err, f.Close())
		if err == nil {
			err = os.Rename(f.Name(), dest)
		}
		if err != nil {
			os.Remove(f.Name())
			return err
		}
	}
	return nil
}

func (s *DB) Started(ctx context.Context, plan string) (string, error) {
	var run string
	err := s.db.QueryRowContext(ctx, "SELECT run FROM plans WHERE id=? AND state='started'", plan).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return run, err
}

// Stage stores a validated projection, without prompts or raw exchanges.
func (s *DB) Stage(ctx context.Context, run, job string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO stages VALUES(?,?,?)", run, job, data)
	return err
}

// EvidenceDir opens the same private run directory used by Artifacts.
func (s *DB) EvidenceDir(id string) (*os.Root, error) {
	if err := s.Artifacts(id, nil); err != nil {
		return nil, err
	}
	return os.OpenRoot(filepath.Join(s.root, "runs", id, "evidence"))
}

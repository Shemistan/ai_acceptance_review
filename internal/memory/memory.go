// Package memory stores owner decisions separately from immutable reports.
package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/store"
)

type DB struct {
	db   *sql.DB
	root string
	now  func() time.Time
}

// Use store.Open's ownership, permissions and version checks. Additional
// tables share the coordinator's transactions without changing user_version.
func Open(ctx context.Context, root string, now func() time.Time) (*DB, error) {
	base, err := store.Open(root, now)
	if err != nil {
		return nil, err
	}
	if err = base.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "state.sqlite"), RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS project_memory(project TEXT,id TEXT,data BLOB,PRIMARY KEY(project,id));
 CREATE TABLE IF NOT EXISTS occurrences(project TEXT,id TEXT,run TEXT,PRIMARY KEY(project,id,run));
 CREATE TABLE IF NOT EXISTS review_stats(project TEXT,run TEXT PRIMARY KEY,data BLOB);
 CREATE TABLE IF NOT EXISTS reuse_edges(source TEXT,dependent TEXT,PRIMARY KEY(source,dependent));
 CREATE TABLE IF NOT EXISTS lost_evidence(run TEXT PRIMARY KEY);
 `)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db, root, now}, nil
}
func (d *DB) Close() error { return d.db.Close() }
func (d *DB) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type Entry struct {
	Obligation string    `json:"obligation_id,omitempty"`
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Text       string    `json:"text"`
	Source     string    `json:"source"`
	Owner      string    `json:"owner"`
	Created    time.Time `json:"created_at"`
	Review     time.Time `json:"review_at"`
	Scope      string    `json:"scope"`
	Evidence   string    `json:"evidence_digest,omitempty"`
	Approved   bool      `json:"approved"`
}

func clean(text string) bool {
	if strings.TrimSpace(text) == "" || len(text) > 1024 || policy.Sensitive(text) || strings.Contains(text, "://") || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	for word := range strings.FieldsSeq(text) {
		if policy.Excluded(word, nil) {
			return false
		}
	}
	return true
}

// Propose records one occurrence per run. Repeated bugs are suggestions,
// never automatically promoted rules.
func (d *DB) Propose(ctx context.Context, project string, e Entry) error {
	if !slices.Contains([]string{"decision", "domain", "adr", "recurring", "false-positive"}, e.Kind) || !clean(project) || !clean(e.ID) || e.Obligation != "" && !clean(e.Obligation) || !clean(e.Scope) || !clean(e.Source) || !clean(e.Text) || e.Evidence != "" && !clean(e.Evidence) || !e.Review.After(d.now()) {
		return errors.New("invalid memory entry")
	}
	e.Approved, e.Owner, e.Created = false, "", d.now().UTC()
	e.Text = report.RedactPersonal(e.Text)
	e.Source = report.RedactPersonal(e.Source)
	return d.write(ctx, func(tx *sql.Tx) error {
		if e.Kind == "recurring" {
			if _, err := tx.Exec("INSERT OR IGNORE INTO occurrences VALUES(?,?,?)", project, e.ID, domain.Digest(e.Source)); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow("SELECT count(*) FROM occurrences WHERE project=? AND id=?", project, e.ID).Scan(&count); err != nil || count < 2 {
				return err
			}
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR IGNORE INTO project_memory VALUES(?,?,?)", project, e.ID, raw)
		return err
	})
}

func (d *DB) List(ctx context.Context, project string) ([]Entry, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT data FROM project_memory WHERE project=? ORDER BY id", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var raw []byte
		var e Entry
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func (d *DB) Approve(ctx context.Context, project, id, owner string) error {
	if !clean(owner) {
		return store.ErrConflict
	}
	return d.write(ctx, func(tx *sql.Tx) error {
		var raw []byte
		if err := tx.QueryRow("SELECT data FROM project_memory WHERE project=? AND id=?", project, id).Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrMissing
			}
			return err
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			return err
		}
		if !e.Review.After(d.now()) || e.Approved {
			return store.ErrConflict
		}
		e.Owner, e.Approved = owner, true
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE project_memory SET data=? WHERE project=? AND id=?", raw, project, id)
		return err
	})
}
func (d *DB) Forget(ctx context.Context, project, id string) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM occurrences WHERE project=? AND id=?", project, id); err != nil {
			return err
		}
		res, err := tx.Exec("DELETE FROM project_memory WHERE project=? AND id=?", project, id)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return store.ErrMissing
			}
		}
		return err
	})
}

// ForPlan returns hints only. A previous rejection applies at most to the
// exact evidence and context, and cannot suppress a mandatory check.
func (d *DB) ForPlan(ctx context.Context, project, scope, evidence string, blind bool) ([]Entry, error) {
	entries, err := d.List(ctx, project)
	if err != nil {
		return nil, err
	}
	now := d.now()
	return slices.DeleteFunc(entries, func(e Entry) bool {
		return !e.Approved || !now.Before(e.Review) || e.Scope != scope || blind && e.Kind != "domain" ||
			e.Kind == "false-positive" && (evidence == "" || e.Evidence != evidence)
	}), nil
}

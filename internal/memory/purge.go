package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/stats"
	"github.com/Shemistan/taskcheck/internal/store"
)

type Preview struct {
	Run        string   `json:"run_id"`
	Project    string   `json:"project_id"`
	Dependents []string `json:"dependent_runs"`
	Memory     bool     `json:"delete_project_memory"`
	Stats      bool     `json:"delete_project_statistics"`
}

func preview(tx *sql.Tx, run string) (Preview, error) {
	p := Preview{Run: run, Dependents: []string{}}
	if !filepath.IsLocal(run) || filepath.Base(run) != run || run == "." {
		return p, store.ErrMissing
	}
	var raw []byte
	var state string
	err := tx.QueryRow("SELECT r.state,m.data FROM runs r JOIN run_meta m ON m.run=r.id WHERE r.id=? AND m.owner=?", run, os.Getuid()).Scan(&state, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, store.ErrMissing
	}
	if err != nil {
		return p, err
	}
	var meta store.Metadata
	if state != "finished" && state != "failed" || json.Unmarshal(raw, &meta) != nil || meta.Project == "" {
		return p, store.ErrConflict
	}
	p.Project = domain.Digest(meta.Project)
	rows, err := tx.Query(`WITH RECURSIVE children(run) AS (
 SELECT dependent FROM reuse_edges WHERE source=? UNION
 SELECT dependent FROM reuse_edges JOIN children ON source=children.run
 ) SELECT run FROM children ORDER BY run`, run)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return p, err
		}
		p.Dependents = append(p.Dependents, id)
	}
	return p, rows.Err()
}
func (d *DB) Preview(ctx context.Context, run string) (p Preview, err error) {
	err = d.write(ctx, func(tx *sql.Tx) error { var e error; p, e = preview(tx, run); return e })
	return
}

// Purge rechecks the preview under the coordinator lock. Remove artifacts
// before commit, so an interrupted deletion can be retried by run ID.
func (d *DB) Purge(ctx context.Context, p Preview) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		current, err := preview(tx, p.Run)
		if err != nil {
			return err
		}
		current.Memory, current.Stats = p.Memory, p.Stats
		if domain.Digest(current) != domain.Digest(p) {
			return store.ErrConflict
		}
		for _, id := range p.Dependents {
			if _, err = tx.Exec("INSERT OR IGNORE INTO lost_evidence VALUES(?)", id); err != nil {
				return err
			}
		}
		if p.Memory {
			for _, q := range []string{"DELETE FROM occurrences WHERE project=?", "DELETE FROM project_memory WHERE project=?"} {
				if _, err = tx.Exec(q, p.Project); err != nil {
					return err
				}
			}
		}
		if p.Stats {
			if _, err = tx.Exec("DELETE FROM review_stats WHERE project=?", p.Project); err != nil {
				return err
			}
		}
		var plan string
		if err = tx.QueryRow("SELECT plan FROM runs WHERE id=?", p.Run).Scan(&plan); err != nil {
			return err
		}
		for _, q := range []string{"DELETE FROM stages WHERE run=?", "DELETE FROM jobs WHERE run=?", "DELETE FROM events WHERE run=?", "DELETE FROM reservations WHERE run=?", "DELETE FROM run_meta WHERE run=?", "DELETE FROM lost_evidence WHERE run=?", "DELETE FROM reuse_edges WHERE source=?1 OR dependent=?1", "DELETE FROM runs WHERE id=?"} {
			if _, err = tx.Exec(q, p.Run); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(`DELETE FROM plans WHERE id=?1 AND NOT EXISTS(SELECT 1 FROM runs WHERE plan=?1) AND NOT EXISTS(SELECT 1 FROM plans WHERE parent=?1)`, plan); err != nil {
			return err
		}
		root, err := os.OpenRoot(d.root)
		if err != nil {
			return err
		}
		defer root.Close()
		info, err := root.Lstat("runs")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !info.IsDir() {
			return store.ErrConflict
		}
		return root.RemoveAll(filepath.Join("runs", p.Run))
	})
}

// Expire uses completion time, never the start/lease timestamp.
func (d *DB) Expire(ctx context.Context, project string, days int) error {
	if days <= 0 {
		days = 14
	}
	cutoff := d.now().AddDate(0, 0, -days)
	rows, err := d.db.QueryContext(ctx, `SELECT r.id,r.result,m.data FROM runs r JOIN run_meta m ON r.id=m.run WHERE r.state='finished' AND m.owner=? ORDER BY r.id`, os.Getuid())
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		var raw, data []byte
		if err = rows.Scan(&id, &raw, &data); err != nil {
			return err
		}
		var meta store.Metadata
		var run domain.Run
		if json.Unmarshal(data, &meta) == nil && domain.Digest(meta.Project) == project && json.Unmarshal(raw, &run) == nil && run.RunID == id && !run.Finished.IsZero() && !run.Finished.After(cutoff) {
			ids = append(ids, id)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		p, err := d.Preview(ctx, id)
		if err != nil {
			return err
		}
		if err = d.Purge(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// Record stores only routing metadata and the source edges needed by purge.
func (d *DB) Record(ctx context.Context, project, run string, samples []stats.Sample, sources []string) error {
	return d.write(ctx, func(tx *sql.Tx) error {
		for _, id := range sources {
			var n int
			if err := tx.QueryRow("SELECT count(*) FROM runs WHERE id=?1 AND state='finished' AND NOT EXISTS(SELECT 1 FROM lost_evidence WHERE run=?1)", id).Scan(&n); err != nil {
				return err
			}
			if n != 1 || id == run {
				return store.ErrConflict
			}
			if _, err := tx.Exec("INSERT OR IGNORE INTO reuse_edges VALUES(?,?)", id, run); err != nil {
				return err
			}
		}
		if samples == nil {
			return nil
		}
		raw, err := json.Marshal(samples)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR IGNORE INTO review_stats VALUES(?,?,?)", project, run, raw)
		return err
	})
}
func (d *DB) Lost(ctx context.Context, run string) (bool, error) {
	var lost bool
	err := d.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM lost_evidence WHERE run=?)", run).Scan(&lost)
	return lost, err
}
func (d *DB) Stage(ctx context.Context, run, key string, dest any) error {
	var raw []byte
	if err := d.db.QueryRowContext(ctx, "SELECT result FROM stages WHERE run=? AND job=?", run, key).Scan(&raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, dest)
}

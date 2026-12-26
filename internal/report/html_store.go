package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/recheck"
	"github.com/Shemistan/taskcheck/internal/store"
)

// SavedHTML follows only the recorded parent in the same project. Use a
// read-only connection even when the state directory predates M5.
func SavedHTML(ctx context.Context, root, run string) ([]byte, store.Metadata, error) {
	r, meta, err := SavedReview(ctx, root, run)
	if err != nil {
		return nil, meta, err
	}
	if err = CheckReuse(ctx, root, &r); err != nil {
		return nil, meta, err
	}
	var previous *domain.Report
	parent := ""
	if r.ParentRun != nil {
		old, m, e := SavedReview(ctx, root, *r.ParentRun)
		if e != nil && !errors.Is(e, store.ErrMissing) {
			return nil, meta, e
		}
		if e == nil && meta.Project != "" && m.Project == meta.Project {
			previous = &old
			parent = old.RunID
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "state.sqlite"), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, meta, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT run,result FROM stages WHERE run IN (?,?) AND job LIKE 'feedback:%' ORDER BY rowid", run, parent)
	if err != nil {
		return nil, meta, err
	}
	defer rows.Close()
	var notes []Assessment
	for rows.Next() {
		var data []byte
		var key string
		var note Assessment
		if err = rows.Scan(&key, &data); err != nil {
			return nil, meta, err
		}
		if json.Unmarshal(data, &note) == nil && key == note.Run {
			notes = append(notes, note)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, meta, err
	}
	var oldVisuals map[string]visual
	if previous != nil {
		oldVisuals = visuals(ctx, root, *previous)
	}
	raw, err := renderHTML(r, previous, notes, oldVisuals, visuals(ctx, root, r))
	return raw, meta, err
}

// CheckReuse is shared by local exports and replay. Only the returned view is
// downgraded on loss of evidence, leaving the saved decision untouched.
func CheckReuse(ctx context.Context, root string, r *domain.Report) error {
	if r.ParentRun == nil {
		return nil
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "state.sqlite"), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	stage := func(run, key string, value any) error {
		var raw []byte
		if err := db.QueryRowContext(ctx, "SELECT result FROM stages WHERE run=? AND job=?", run, key).Scan(&raw); err != nil {
			return err
		}
		return json.Unmarshal(raw, value)
	}
	var selection recheck.Selection
	err = stage(r.RunID, "m5:selection", &selection)
	marked := slices.ContainsFunc(r.Limitations, func(line string) bool { return strings.HasPrefix(line, "Перенесено из ") })
	if !marked && (errors.Is(err, sql.ErrNoRows) || err == nil && len(selection.Links) == 0 && len(selection.Reuse) == 0) {
		return nil
	}
	var old, next recheck.Graph
	parent, _, e := SavedReview(ctx, root, *r.ParentRun)
	if err == nil && e == nil && len(selection.Links) > 0 && stage(parent.RunID, "m5:graph", &old) == nil && stage(r.RunID, "m5:graph", &next) == nil && next.Snapshot == r.Snapshot {
		dir, e := recheck.OpenEvidence(root, parent.RunID)
		if e == nil {
			defer dir.Close()
			if recheck.VerifySelection(ctx, selection, parent, old, next, evidence.Files{Root: dir, Prefix: "E-"}) {
				return nil
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.Complete = false
	if r.Exit == 0 || r.Exit == 21 {
		r.Verdict, r.Exit = "inconclusive", 20
	}
	r.Gaps = append(slices.Clone(r.Gaps), domain.Missing("run", r.RunID, "artifact_lost", "Перенесённое доказательство недоступно", "Выполнить полный повтор"))
	return nil
}

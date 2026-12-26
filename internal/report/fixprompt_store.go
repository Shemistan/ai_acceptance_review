package report

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/store"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// SavedReview never creates or migrates a database. store.Open can do both,
// and DB.Load can reclaim an expired lease even during a lookup.
func SavedReview(ctx context.Context, root, run string) (domain.Report, store.Metadata, error) {
	var r domain.Report
	var meta store.Metadata
	if !filepath.IsAbs(root) || !validID(run) {
		return r, meta, store.ErrMissing
	}
	file := filepath.Join(root, "state.sqlite")
	for _, name := range []string{root, file} {
		fi, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return r, meta, store.ErrMissing
		}
		if err != nil || fi.Mode().Perm()&0077 != 0 || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Getuid() ||
			name == root && !fi.IsDir() || name == file && !fi.Mode().IsRegular() {
			return r, meta, errors.New("state: expected private storage")
		}
	}
	u := url.URL{Scheme: "file", Path: file, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return r, meta, err
	}
	defer db.Close()
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return r, meta, err
	}
	if version != 2 && version != 3 {
		return r, meta, errors.New("unsupported: state schema")
	}
	var raw, data []byte
	var plan string
	err = db.QueryRowContext(ctx, `SELECT r.result, r.plan, m.data FROM runs r
		LEFT JOIN run_meta m ON m.run = r.id
		WHERE r.id = ? AND r.state = 'finished' AND (m.run IS NULL OR m.owner = ?)`,
		run, os.Getuid()).Scan(&raw, &plan, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return r, meta, store.ErrMissing
	}
	if err != nil {
		return r, meta, err
	}
	if schemas.Decode(raw, &r) != nil || len(data) > 0 && schemas.Decode(data, &meta) != nil {
		return domain.Report{}, store.Metadata{}, errors.New("invalid_output: saved review")
	}
	if r.RunID != run || r.State != "finished" || r.ID != plan || r.Version != 1 {
		return domain.Report{}, store.Metadata{}, store.ErrConflict
	}
	return r, meta, nil
}

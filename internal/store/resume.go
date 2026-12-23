package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
)

var ErrUnknown = errors.New("unknown: повтор возможного списания требует --retry-unknown")

func (s *DB) Command(ctx context.Context, id string) (string, error) {
	var cmd string
	err := s.db.QueryRowContext(ctx, "SELECT command FROM reservations JOIN runs ON reservations.run=runs.id AND reservations.request=runs.request WHERE runs.id=?", id).Scan(&cmd)
	return cmd, err
}

func (s *DB) SaveCheckpoint(ctx context.Context, run, job string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO stages VALUES(?,?,?)", run, job, data); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO checkpoints VALUES(?,?,?)", run, job, domain.Digest(data))
		return err
	})
}
func (s *DB) Checkpoint(ctx context.Context, run, job string) ([]byte, error) {
	var digest string
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT digest,result FROM checkpoints JOIN stages USING(run,job) WHERE run=? AND job=?", run, job).Scan(&digest, &data)
	if err == sql.ErrNoRows {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	if domain.Digest(data) != digest {
		return nil, ErrConflict
	}
	return data, nil
}

// Resume claims an interrupted run once. A crash after committing a
// validated checkpoint needs no new invocation. Otherwise retain the old
// debit and mark the attempt unknown, even if the user declines to retry.
func (s *DB) Resume(ctx context.Context, id string, retry bool) (map[string]domain.Job, error) {
	latest := map[string]domain.Job{}
	blocked := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRow("SELECT state FROM runs JOIN run_meta ON run=id WHERE id=? AND owner=?", id, os.Getuid()).Scan(&state); err != nil {
			return err
		}
		if state != "interrupted" {
			return ErrConflict
		}
		rows, err := tx.Query(`SELECT j.data,c.digest,s.result FROM jobs j LEFT JOIN checkpoints c ON c.run=j.run AND c.job=j.id LEFT JOIN stages s ON s.run=c.run AND s.job=c.job WHERE j.run=? AND j.attempt=(SELECT max(attempt) FROM jobs k WHERE k.run=j.run AND k.id=j.id)`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var j domain.Job
			var raw, result []byte
			var sum sql.NullString
			if err = rows.Scan(&raw, &sum, &result); err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &j); err != nil {
				return err
			}
			if sum.Valid {
				if domain.Digest(result) != sum.String {
					return ErrConflict
				}
				j.Status, j.Error = "succeeded", ""
			} else if j.Status == "succeeded" {
				return ErrConflict
			} else if j.Status == "running" || j.Status == "reserved" || j.Status == "cancelled" && j.Usage > 0 {
				j.Status, j.Error = "unknown", "unknown"
			}
			if j.Status == "unknown" && !retry {
				blocked = true
			}
			latest[j.ID] = j
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, j := range latest {
			raw, err := json.Marshal(j)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE jobs SET data=? WHERE run=? AND id=? AND attempt=?", raw, id, j.ID, j.Attempts); err != nil {
				return err
			}
		}
		if blocked {
			return nil
		}
		if _, err = tx.Exec("UPDATE runs SET state='preparing',cancelled=0 WHERE id=?", id); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE run_meta SET pid=?,expires=?,failure=0 WHERE run=?", os.Getpid(), s.now().Add(time.Minute).Unix(), id); err != nil {
			return err
		}
		return s.event(tx, id, "", "resumed", "")
	})
	if err == nil && blocked {
		return nil, ErrUnknown
	}
	return latest, err
}

func (s *DB) Renew(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE run_meta SET expires=? WHERE run=? AND pid=? AND owner=?", s.now().Add(time.Minute).Unix(), id, os.Getpid(), os.Getuid())
	return err
}

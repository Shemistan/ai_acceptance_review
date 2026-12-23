package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
)

func TestContractReservations(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.FixedZone("plus7", 7*3600)) }
	root := filepath.Join(t.TempDir(), "state")
	db, err := Open(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := Open(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	ctx := t.Context()
	a := Action{ID: "r", Request: "same", Project: "demo", Command: "review", Digest: "a", Plan: "p", Budget: "b", Limit: 3}
	if _, replay, err := db.Reserve(ctx, a); err != nil || replay {
		t.Fatal(replay, err)
	}
	a.ID = "different"
	if id, replay, err := other.Reserve(ctx, a); err != nil || !replay || id != "r" {
		t.Fatal(id, replay, err)
	}
	a.Digest = "changed"
	if _, _, err := db.Reserve(ctx, a); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	var started atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		s := []*DB{db, other}[i%2]
		wg.Go(func() {
			j := domain.Job{ID: fmt.Sprint(i), Status: "queued", Attempts: 1}
			if err := s.Job(ctx, "r", "b", j); err != nil {
				t.Error(err)
				return
			}
			j.Status = "running"
			if err := s.Job(ctx, "r", "b", j); err == nil {
				started.Add(1)
			} else if !errors.Is(err, ErrBudget) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	u, err := db.Usage(ctx, "b")
	if err != nil || u.Remaining != 0 || u.Calls != 3 || started.Load() != 3 {
		t.Fatal(err, u, started.Load())
	}
	rows, err := db.db.Query("SELECT seq, at FROM events ORDER BY seq")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seq := 0
	for rows.Next() {
		var got int
		var at time.Time
		if err = rows.Scan(&got, &at); err != nil || got <= seq || !at.Equal(now()) || at.Hour() != 3 {
			t.Fatal(got, at, err)
		}
		seq = got
	}
	if err = rows.Err(); err != nil || seq != 12 {
		t.Fatal(seq, err)
	}
	if fi, err := os.Stat(filepath.Join(root, "state.sqlite")); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal(err, fi)
	}
}

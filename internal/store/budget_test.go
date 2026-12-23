package store

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
)

func TestT17_CostReservation(t *testing.T) {
	for _, mode := range []string{"hard", "group", "provider", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "state")
			ctx := t.Context()
			var clients []*DB
			for range 2 {
				db, err := Open(root, time.Now)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				clients = append(clients, db)
			}
			c := config.Defaults()
			cap, bound := 1.0, 0.60
			profile := config.Profile{Adapter: "external-json-v1", QuotaGroup: "shared", CostBound: &bound}
			switch mode {
			case "hard", "unknown":
				c.Limits.MaxCost, c.Limits.CostPolicy = &cap, "hard"
				if mode == "unknown" {
					profile.CostBound = nil
				}
			case "group":
				c.Quotas = map[string]int{"shared": 1}
			case "provider":
				c.Providers = map[string]int{profile.Adapter: 1}
			}
			c.Profiles = map[string]config.Profile{"a": profile, "b": profile}
			a := Action{ID: "r", Request: "q", Project: "proj", Command: "review", Digest: "d", Plan: "p", Budget: "b", Limit: 24, Config: c}
			if _, _, err := clients[0].Reserve(ctx, a); err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			var admitted atomic.Int32
			var wg sync.WaitGroup
			for i, id := range []string{"a", "b"} {
				j := domain.Job{ID: id, Profile: id, Status: "queued", Attempts: 1}
				if err := clients[i].Job(ctx, "r", "b", j); err != nil {
					t.Fatal(err)
				}
				j.Status = "running"
				wg.Go(func() {
					<-start
					if err := clients[i].Job(ctx, "r", "b", j); err == nil {
						admitted.Add(1)
					} else if !errors.Is(err, ErrBudget) {
						t.Error(err)
					}
				})
			}
			close(start)
			wg.Wait()
			want := int32(1)
			if mode == "unknown" {
				want = 0
			}
			if admitted.Load() != want {
				t.Fatal(admitted.Load())
			}
		})
	}
}

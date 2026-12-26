package runner

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestContractQueue(t *testing.T) {
	var active, peak atomic.Int32
	ready := make(chan string, 3)
	release := make(chan struct{})
	job := func(id, profile string, deps ...string) Task {
		return Task{ID: id, Profile: profile, DependsOn: deps, Run: func(ctx context.Context) error {
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			ready <- id
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}
	}
	tasks := []Task{job("dependent", "a", "first"), job("first", "a"), job("limited", "a"), job("other", "b")}
	q := Queue{Parallel: 2, ProfileLimits: map[string]int{"a": 1}}
	ch := make(chan []Result, 1)
	go func() {
		r, err := q.Run(t.Context(), tasks)
		if err != nil {
			t.Error(err)
		}
		ch <- r
	}()
	started := []string{<-ready, <-ready}
	close(release)
	results := <-ch
	if !slices.Contains(started, "first") || !slices.Contains(started, "other") || peak.Load() != 2 || results[0].ID != "dependent" || results[0].Status != "succeeded" {
		t.Fatal(started, results, peak.Load())
	}
	tasks[1].DependsOn = []string{"dependent"}
	if _, err := q.Run(t.Context(), tasks); err == nil {
		t.Fatal("cycle")
	}
}
func TestContractQueueCancellation(t *testing.T) {
	q := Queue{Parallel: 1}
	tasks := []Task{{ID: "a", Timeout: time.Millisecond, Run: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}, {ID: "b", DependsOn: []string{"a"}, Run: func(context.Context) error { t.Error("ran dependent"); return nil }}, {ID: "c", Run: func(context.Context) error { return errors.New("unavailable") }}}
	r, err := q.Run(t.Context(), tasks)
	if err != nil || r[0].Status != "timed_out" || r[1].Status != "skipped" || r[2].Status != "failed" {
		t.Fatal(r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	tasks[0].Run = func(context.Context) error { cancel(); return ctx.Err() }
	r, err = q.Run(ctx, tasks)
	for _, result := range r {
		if err != nil || result.Status != "cancelled" {
			t.Fatal(r, err)
		}
	}
}

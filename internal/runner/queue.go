package runner

import (
	"context"
	"errors"
	"slices"
	"time"
)

type Task struct {
	ID        string
	DependsOn []string
	Profile   string
	Timeout   time.Duration
	Run       func(context.Context) error
}
type Result struct {
	ID, Status string
	Err        error
}
type Queue struct {
	Parallel      int
	ProfileLimits map[string]int
}

// Run validates the complete DAG before starting any work. Only the
// coordinator owns the ready set, dependency outcomes and profile slots.
func (q Queue) Run(ctx context.Context, tasks []Task) ([]Result, error) {
	if q.Parallel < 1 {
		return nil, errors.New("invalid parallelism")
	}
	index := map[string]Task{}
	for _, t := range tasks {
		if _, ok := index[t.ID]; ok || t.ID == "" || t.Run == nil {
			return nil, errors.New("invalid job")
		}
		index[t.ID] = t
	}
	seen := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		if seen[id] != 0 {
			return seen[id] == 2
		}
		t, ok := index[id]
		if !ok {
			return false
		}
		seen[id] = 1
		for _, d := range t.DependsOn {
			if !visit(d) {
				return false
			}
		}
		seen[id] = 2
		return true
	}
	for id := range index {
		if !visit(id) {
			return nil, errors.New("invalid dependency graph")
		}
	}
	pending := slices.Clone(tasks)
	outcomes := map[string]Result{}
	busy := map[string]int{}
	done := make(chan Result, min(q.Parallel, len(tasks)))
	active := 0
	for len(pending) > 0 || active > 0 {
		rest := pending[:0]
		for _, t := range pending {
			ready, failed := true, false
			for _, d := range t.DependsOn {
				r, ok := outcomes[d]
				ready = ready && ok
				failed = failed || ok && r.Status != "succeeded"
			}
			limit := q.ProfileLimits[t.Profile]
			switch {
			case ctx.Err() != nil:
				outcomes[t.ID] = Result{t.ID, cancelStatus(ctx), ctx.Err()}
			case failed:
				outcomes[t.ID] = Result{t.ID, "skipped", errors.New("dependency_failed")}
			case !ready || active >= q.Parallel || limit > 0 && busy[t.Profile] >= limit:
				rest = append(rest, t)
			default:
				active++
				busy[t.Profile]++
				go func() {
					child := ctx
					if t.Timeout > 0 {
						var cancel context.CancelFunc
						child, cancel = context.WithTimeout(ctx, t.Timeout)
						defer cancel()
					}
					err := t.Run(child)
					state := "succeeded"
					if child.Err() != nil {
						state, err = cancelStatus(child), child.Err()
					} else if err != nil {
						state = "failed"
					}
					done <- Result{t.ID, state, err}
				}()
			}
		}
		pending = rest
		if active != 0 {
			r := <-done
			outcomes[r.ID] = r
			active--
			busy[index[r.ID].Profile]--
		}
	}
	results := make([]Result, 0, len(tasks))
	for _, t := range tasks {
		results = append(results, outcomes[t.ID])
	}
	return results, nil
}
func cancelStatus(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timed_out"
	}
	return "cancelled"
}

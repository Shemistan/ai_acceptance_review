package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
)

type completedChecks struct {
	Plan         string
	Observations []domain.Observation
	Evidence     []string
	Execution    string
	Ran          int
	Limitations  []string
	Obligations  []domain.Obligation
	Gaps         []domain.Gap
}

// Commit the check batch before dispatching any reviewer. A resumed run
// must use the same evidence bytes even when the stand is no longer up.
func (e Engine) measureOnce(ctx context.Context, saved Saved, p *domain.Plan, s snapshot.Snapshot) (measurements, error) {
	const key = "measurements"
	var m measurements
	if e.PreviousJobs != nil {
		raw, err := e.Ledger.Checkpoint(ctx, e.Run, key)
		if err == nil {
			var v completedChecks
			if json.Unmarshal(raw, &v) != nil || v.Plan != p.Digest || s.ID != p.Snapshot {
				return m, store.ErrConflict
			}
			for _, id := range v.Evidence {
				hash, ok := strings.CutPrefix(id, "E-")
				if !ok || e.Checks == nil || e.Checks.Store == nil {
					return m, store.ErrConflict
				}
				data, err := e.Checks.Store.Get(ctx, hash+".json")
				if err != nil || source.Hash(string(data)) != hash {
					return m, store.ErrConflict
				}
			}
			for _, obs := range v.Observations {
				if !obs.Verified {
					continue
				}
				switch obs.Comparator {
				case "event_delivery_v1", "postgres_migration_v1", "cli_latency_v1", "external_cli_v1":
					var detail struct {
						Reference string `json:"reference_digest"`
					}
					if json.Unmarshal(obs.Actual, &detail) != nil {
						return m, store.ErrConflict
					}
					if detail.Reference == "" && obs.Comparator == "external_cli_v1" {
						continue
					}
					hash, ok := strings.CutPrefix(detail.Reference, "sha256:")
					if !ok || e.Checks == nil || e.Checks.Store == nil {
						return m, store.ErrConflict
					}
					data, err := e.Checks.Store.Get(ctx, hash+".json")
					if err != nil || source.Hash(string(data)) != hash {
						return m, store.ErrConflict
					}
				}
			}
			p.Obligations, p.Gaps = v.Obligations, v.Gaps
			return measurements{observations: v.Observations, evidence: v.Evidence, execution: v.Execution, ran: v.Ran, limitations: v.Limitations}, nil
		}
		if !errors.Is(err, store.ErrMissing) {
			return m, err
		}
	}
	m = e.measure(ctx, saved, p, s)
	e.importCI(ctx, saved.Binding, p, &m)
	if ctx.Err() != nil {
		return m, ctx.Err()
	}
	v := completedChecks{p.Digest, m.observations, m.evidence, m.execution, m.ran, m.limitations, p.Obligations, p.Gaps}
	return m, e.Ledger.SaveCheckpoint(context.WithoutCancel(ctx), e.Run, key, v)
}

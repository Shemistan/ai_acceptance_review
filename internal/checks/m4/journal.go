package m4

import (
	"context"

	"github.com/Shemistan/taskcheck/internal/evidence"
)

// JournalEntry comes from the kernel's execution log, never from an agent.
type JournalEntry struct {
	Observation evidence.Observation
	Evidence    evidence.Evidence
}

type Claim struct{ Package, Test string }
type Reconciliation struct {
	Accepted   []bool
	Duplicates []string // distinct evidence IDs, irrespective of reviewer votes
}

// Reconcile matches one frozen attempt. A logged test pass only confirms
// execution. A reproduced duplicate is retained even with zero claims.
func Reconcile(ctx context.Context, store evidence.Store, want evidence.Scope, claims []Claim, log []JournalEntry) Reconciliation {
	out := Reconciliation{Accepted: make([]bool, len(claims))}
	seen := map[string]bool{}
	for _, entry := range log {
		o := Verify(ctx, store, want, entry.Observation, entry.Evidence)
		if o.Sample != "candidate" || o.Environment.Isolation != "oci" || o.Environment.Execution != "real" || !o.Confirmed {
			continue
		}
		switch o.Source {
		case "go-test":
			if o.Comparator != "test_pass_v1" || o.Result != "satisfied" || o.Actual.Exit == nil || *o.Actual.Exit != 0 || o.Actual.Cached ||
				o.Actual.Count <= 0 || o.Actual.TestDigest == "" || o.Actual.Package == "" {
				continue
			}
			for i, c := range claims {
				if c.Package != o.Actual.Package || !testName.MatchString(c.Test) {
					continue
				}
				for _, test := range o.Actual.Tests {
					if test.Name == c.Test && test.Status == "pass" {
						out.Accepted[i] = true
					}
				}
			}
		case "event_delivery":
			id := entry.Evidence.ID
			if o.Verified && o.Comparator == "event_delivery_v1" && o.Result == "violated" && o.Actual.Count > 1 && !seen[id] {
				out.Duplicates = append(out.Duplicates, id)
				seen[id] = true
			}
		}
	}
	return out
}

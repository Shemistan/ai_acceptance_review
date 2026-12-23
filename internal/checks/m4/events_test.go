package m4

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type services struct {
	binding   evidence.Binding
	mode      string
	received  []Event
	effects   []Event
	restarted bool
}

func (s *services) Start(_ context.Context, e sandbox.Engine, _ sandbox.Labels) (evidence.Binding, evidence.Environment, error) {
	env := (Runner{Engine: e}).environment()
	env.ImageDigest, env.Toolchain, env.BuildLocation = digest([]byte("consumer")), "go1.27.5", "host"
	b := s.binding.Clone()
	if s.mode == "wrong producer build" {
		b.Units["orders"] = evidence.Unit{Revision: "other", Digest: digest([]byte("wrong"))}
	}
	return b, env, nil
}
func (s *services) Publish(_ context.Context, action string) (Event, error) {
	if s.mode == "wrong action" {
		action = "another"
	}
	return Event{"message", action, "orders"}, nil
}
func (s *services) Deliver(_ context.Context, e Event, down bool) (Delivery, error) {
	s.received = append(s.received, e)
	if down {
		return DependencyFailed, nil
	}
	if s.mode == "outage" {
		return "", errors.New("broker unavailable")
	}
	if s.mode == "duplicate" || !slices.Contains(s.effects, e) {
		s.effects = append(s.effects, e)
	}
	return Acknowledged, nil
}
func (s *services) RestartConsumer(context.Context) error { s.restarted = true; return nil }
func (s *services) Read(_ context.Context, action string) (Effects, error) {
	x := Effects{Action: action, Consumer: "app", Count: len(s.effects)}
	if x.Count != 0 {
		x.EventID = s.effects[0].ID
	}
	if s.restarted && s.mode == "foreign read" {
		x.EventID = "unrelated"
	}
	return x, nil
}

func eventTest(t *testing.T, mode string) (Runner, Target, Result) {
	t.Helper()
	r, target, e := setup(t)
	target.Units["orders"] = evidence.Unit{Revision: "orders-rev", Digest: digest([]byte("orders"))}
	target.Revisions["orders"] = "orders-rev"
	stand := &services{binding: target.Binding, mode: mode}
	result := r.Events(t.Context(), target, EventRecipe{"orders", "app", "create-1"}, stand)
	if e.reaps != 1 {
		t.Fatal("event stand not reaped")
	}
	if result.Observation.Confirmed {
		d := details[EventTrace](t, r, result)
		if !stand.restarted || len(stand.received) != 3 || stand.received[0] != stand.received[2] ||
			!slices.Equal(d.Steps, []string{"initial", "published", "dependency_failed", "ack_timeout", "restarted", "redelivered"}) ||
			!slices.Equal(d.Counts, []int{0, 0, 1, len(stand.effects)}) {
			t.Fatal(d)
		}
	}
	return r, target, result
}

func TestT22_EventRecovery(t *testing.T) {
	for _, tc := range []struct{ name, status, reason string }{
		{"idempotent", "satisfied", ""}, {"duplicate", "violated", "product_mismatch"}, {"outage", "not_verified", "environment_error"},
		{"wrong producer build", "invalid", "binding_mismatch"}, {"wrong action", "invalid", "binding_mismatch"}, {"foreign read", "invalid", "binding_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, result := eventTest(t, tc.name)
			check(t, result, tc.status, tc.reason)
		})
	}
}

// Exercise the verifier on a synthetic journal with the format of a retained
// OCI run. The replay itself must not qualify as a live confirmation.
func TestT22_Reconcile(t *testing.T) {
	r, target, dup := eventTest(t, "duplicate")
	claims := []Claim{{"pkg", "TestReal"}, {"pkg", "TestAbsent"}, {"elsewhere", "TestReal"}}
	ctx := t.Context()
	replay := JournalEntry{dup.Observation, dup.Evidence}
	if len(Reconcile(ctx, r.Store, target.Scope, claims, []JournalEntry{replay}).Duplicates) != 0 {
		t.Fatal("replay credited")
	}
	journal := func(record evidence.Record) JournalEntry {
		record.Environment.Isolation, record.Environment.Execution = "oci", "real"
		ev, err := evidence.Save(ctx, r.Store, record, nil)
		if err != nil {
			t.Fatal(err)
		}
		return JournalEntry{evidence.Observation{Record: record, Evidence: []string{ev.ID}}, ev}
	}
	entry := journal(dup.Observation.Record)
	got := Reconcile(ctx, r.Store, target.Scope, nil, []JournalEntry{entry, entry})
	if !slices.Equal(got.Duplicates, []string{entry.Evidence.ID}) {
		t.Fatal(got)
	}
	// Four reviewers claiming test success cannot cancel a physical duplicate.
	votes := slices.Repeat([]Claim{{"pkg", "TestAbsent"}}, 4)
	got = Reconcile(ctx, r.Store, target.Scope, votes, []JournalEntry{entry})
	if len(got.Duplicates) != 1 || slices.Contains(got.Accepted, true) {
		t.Fatal(got)
	}
	entry.Observation.Actual.Count++
	if len(Reconcile(ctx, r.Store, target.Scope, nil, []JournalEntry{entry}).Duplicates) > 0 {
		t.Fatal("tampered log")
	}
	record := dup.Observation.Record
	record.Source, record.Comparator, record.Result, record.ReasonCode, record.Reason = "go-test", "test_pass_v1", "satisfied", "", ""
	exit := 0
	record.Actual = evidence.Facts{Count: 1, Package: "pkg", TestDigest: "digest", Exit: &exit, Tests: []evidence.Test{{Name: "TestReal", Status: "pass"}}}
	log := []JournalEntry{journal(record)}
	got = Reconcile(ctx, r.Store, target.Scope, claims, log)
	if !slices.Equal(got.Accepted, []bool{true, false, false}) {
		t.Fatal(got)
	}
	record.Actual.Cached = true
	if slices.Contains(Reconcile(ctx, r.Store, target.Scope, claims, []JournalEntry{journal(record)}).Accepted, true) {
		t.Fatal("cached pass")
	}
	target.Attempt = "foreign"
	if slices.Contains(Reconcile(ctx, r.Store, target.Scope, claims, log).Accepted, true) {
		t.Fatal("wrong attempt")
	}
}

func TestT22_LostTrace(t *testing.T) {
	r, target, result := eventTest(t, "duplicate")
	files := r.Store.(evidence.Files)
	if err := files.Root.Remove(result.Observation.Actual.Reference[7:] + ".json"); err != nil {
		t.Fatal(err)
	}
	o := Verify(t.Context(), r.Store, target.Scope, result.Observation, result.Evidence)
	if o.Result != "invalid" || o.ReasonCode != "artifact_unavailable" || o.Verified {
		t.Fatal(o)
	}
}

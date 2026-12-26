package evidence

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestT75_Applicability(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := Files{Root: root}
	hash := "sha256:" + strings.Repeat("a", 64)
	b := Binding{RunID: "r", SnapshotID: "s", Sample: "candidate", Subject: "main", Service: "api", Revision: "rev", Revisions: map[string]string{"main": "rev"}, Units: map[string]Unit{"api": {"rev", hash}, "static": {"rev", hash}}}
	scope := Scope{Binding: b, Scenario: "scenario", Check: "check", Assertion: "assert", Attempt: "try", Obligation: "ob", Actor: "one", Session: "new", PlanDigest: "frozen"}
	r := Record{Scope: scope, Result: "satisfied", Kind: "behavior", Source: "go-service", Version: 1, RecipeVersion: 1, Comparator: "equal_v1", ObservedAt: time.Unix(1, 0), Confirmed: true}
	r.Environment.Isolation, r.Environment.Execution = "oci", "real"
	r.Environment.BuildLocation, r.Environment.Toolchain, r.Environment.ImageDigest = "host", "go1.27.5", hash
	save := func(r Record) (Observation, Evidence) {
		ev, err := Save(t.Context(), store, r, nil)
		if err != nil {
			t.Fatal(err)
		}
		return Observation{Record: r, Evidence: []string{ev.ID}}, ev
	}
	o, ev := save(r)
	if !Verify(t.Context(), store, scope, o, ev).Domain().Verified {
		t.Fatal("valid evidence rejected")
	}
	if _, err := Save(t.Context(), store, r, nil); err == nil {
		t.Fatal("artifact overwritten")
	}
	for _, change := range []func(*Scope){
		func(s *Scope) { s.RunID = "other" }, func(s *Scope) { s.SnapshotID = "other" }, func(s *Scope) { s.Subject = "x" },
		func(s *Scope) { s.Sample = "control" }, func(s *Scope) { s.Service = "svc" }, func(s *Scope) { s.Actor = "two" }, func(s *Scope) { s.Session = "reused" },
		func(s *Scope) { s.Attempt = "old" }, func(s *Scope) { s.Units["static"] = Unit{"rev", "sha256:" + strings.Repeat("b", 64)} },
	} {
		want := scope
		want.Binding = b.Clone()
		change(&want)
		if got := Verify(t.Context(), store, want, o, ev); got.Result != "invalid" || got.Verified {
			t.Fatal(got)
		}
	}
	if err = root.WriteFile(ev.ArtifactRef, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if Verify(t.Context(), store, scope, o, ev).Result != "invalid" {
		t.Fatal("tampered artifact accepted")
	}
	r.Confirmed = false
	o, ev = save(r)
	if Verify(t.Context(), store, scope, o, ev).Result != "invalid" {
		t.Fatal("preconditions")
	}
	r.Reason = "Bearer abcdef123456"
	if _, err := Save(t.Context(), store, r, nil); err == nil {
		t.Fatal("saved secret")
	}
}

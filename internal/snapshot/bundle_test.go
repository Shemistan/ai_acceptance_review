package snapshot_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/internal/source/pr"
	"github.com/Shemistan/taskcheck/internal/verdict"
)

var (
	base   = strings.Repeat("a", 40)
	card   = strings.Repeat("b", 40)
	export = strings.Repeat("c", 40)
)

type repositories struct {
	t                                       *testing.T
	file, manifest                          string
	reader                                  snapshot.BundleReader
	attempts                                []pr.Ref
	missing, moved, wrongURL, missingObject bool
	cardSHA                                 string
}

func fixture(t *testing.T) *repositories {
	t.Helper()
	dir := t.TempDir()
	raw, err := os.ReadFile("../../testdata/m4/bundle.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f := &repositories{t: t, file: filepath.Join(dir, "bundle.yaml"), manifest: string(raw), cardSHA: card}
	f.reader = snapshot.BundleReader{
		Roots: []string{filepath.Join(dir, "services")}, Process: f,
		Privacy: config.Privacy{Network: "allowlist", RemoteSources: []string{"contacts-github", "exports-github"}},
		PR:      pr.Reader{Client: f, Remotes: map[string]string{}},
	}
	for _, id := range []string{"contacts", "exports"} {
		if err := os.MkdirAll(filepath.Join(dir, "services", id), 0700); err != nil {
			t.Fatal(err)
		}
		f.reader.PR.Remotes[id+"-github"] = "https://git.invalid/" + id + ".git"
	}
	f.write(f.manifest)
	return f
}

func (f *repositories) write(text string) {
	f.t.Helper()
	if err := os.WriteFile(f.file, []byte(text), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *repositories) capture() snapshot.Bundle {
	f.t.Helper()
	b, err := f.reader.Capture(f.t.Context(), f.file)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *repositories) PullRequest(_ context.Context, ref pr.Ref) (pr.Metadata, error) {
	f.attempts = append(f.attempts, ref)
	head := f.cardSHA
	if ref.RemoteID == "exports-github" {
		if f.missing {
			return pr.Metadata{}, errors.New("unavailable")
		}
		head = export
		if f.moved && len(f.attempts) > 1 {
			head = strings.Repeat("d", 40)
		}
	}
	return pr.Metadata{Repository: f.reader.PR.Remotes[ref.RemoteID], Number: ref.Number, HeadSHA: head, BaseSHA: base}, nil
}

// Simulate only the local, read-only Git commands used by Capture. There is
// no Git repository, network, checkout or implicit resolution of PR refs.
func (f *repositories) Run(_ context.Context, dir, name string, in []byte, args ...string) ([]byte, error) {
	f.t.Helper()
	for len(args) > 1 && args[0] == "-c" {
		args = args[2:]
	}
	if name != "git" || len(args) == 0 {
		f.t.Fatalf("unexpected command %s %v", name, args)
	}
	id := filepath.Base(dir)
	data := id + " content"
	oid := strings.Repeat("1", 40)
	if id == "exports" {
		oid = strings.Repeat("2", 40)
	}
	last := args[len(args)-1]
	switch args[0] {
	case "remote":
		if !slices.Equal(args, []string{"remote", "get-url", "--all", "origin"}) {
			f.t.Fatal(args)
		}
		if f.wrongURL && id == "exports" {
			return []byte("https://other.invalid/repo"), nil
		}
		return []byte(f.reader.PR.Remotes[id+"-github"] + "\n"), nil
	case "rev-parse":
		switch strings.TrimSuffix(last, "^{commit}") {
		case "--show-prefix":
			return nil, nil
		case base, "origin/main":
			return []byte(base), nil
		case "feature/card", card:
			return []byte(f.cardSHA), nil
		case export:
			if f.missingObject {
				return nil, errors.New("missing object")
			}
			return []byte(export), nil
		}
	case "merge-base":
		return []byte(base), nil
	case "ls-files":
		return nil, nil
	case "ls-tree":
		if last == base || last == "HEAD" {
			return nil, nil
		}
		if id == "contacts" && last != f.cardSHA || id == "exports" && last != export {
			f.t.Fatal("wrong tree", id, last)
		}
		return fmt.Appendf(nil, "100644 blob %s\tmain.go\x00", oid), nil
	case "cat-file":
		if string(in) != oid+"\n" {
			f.t.Fatal("wrong blob", id, string(in))
		}
		if last == "--batch-check=%(objectsize)" {
			return fmt.Appendf(nil, "%d\n", len(data)), nil
		}
		if last == "--batch" {
			return fmt.Appendf(nil, "%s blob %d\n%s\n", oid, len(data), data), nil
		}
	}
	f.t.Fatalf("unexpected git operation %v", args)
	return nil, nil
}

// Synthetic, independently compared results for two mandatory obligations.
// Only version-bound outcomes may enter the existing verdict kernel.
func evaluate(b snapshot.Bundle) domain.Report {
	p := domain.Plan{Snapshot: b.ID, ReviewType: "acceptance", Simulation: true}
	var observations []domain.Observation
	var evidence []string
	for _, c := range []struct{ id, subject, revision, result string }{
		{"AC-01", "contacts", card, "satisfied"}, {"AC-02", "exports", export, "violated"},
	} {
		p.Criteria = append(p.Criteria, domain.Criterion{ID: c.id, Mandatory: true})
		o := domain.Obligation{ID: "O-" + c.id, Criterion: c.id, Subject: c.subject, Required: true, Evidence: []string{"behavior"}}
		p.Obligations = append(p.Obligations, o)
		got := b.CheckObservation(b.ID, []string{c.subject}, map[string]string{c.subject: c.revision}, c.result)
		if got == "invalid" {
			continue
		}
		id := "E-" + c.subject
		evidence = append(evidence, id)
		observations = append(observations, domain.Observation{Obligation: o.ID, Subject: c.subject, Snapshot: b.ID, Sample: "candidate", Kind: "behavior", Result: got, Evidence: []string{id}, Verified: true})
	}
	return verdict.Evaluate(verdict.Input{Plan: p, Observations: observations, Evidence: evidence, Freshness: "current"})
}

func TestT54_Bundle(t *testing.T) {
	f := fixture(t)
	b := f.capture()
	a, _ := b.Subject("contacts")
	z, _ := b.Subject("exports")
	if a.Snapshot == nil || z.Snapshot == nil || a.Digest == z.Digest || a.Snapshot.HeadSHA != card || z.Snapshot.HeadSHA != export {
		t.Fatal(b.Subjects)
	}
	for _, s := range b.Subjects {
		file, ok := b.File(s.ID, "main.go")
		if !ok || string(file.Data) != s.ID+" content" {
			t.Fatal(s.ID, file)
		}
	}
	if _, ok := b.File("unknown", "main.go"); ok {
		t.Fatal("cross-subject lookup")
	}
	r := evaluate(b)
	if r.Exit != 10 || r.Obligations[0].Status != "passed" || r.Obligations[1].Status != "failed" ||
		z.ScopeStatus([]string{"not_verified", r.Obligations[1].Status}) != "failed" || len(r.Findings) != 1 ||
		!slices.Equal(r.Findings[0].Subjects, []string{"exports"}) {
		t.Fatal(r)
	}
	sections := strings.Split(f.manifest, "  - id: ")
	f.write(sections[0] + "  - id: " + sections[2] + "  - id: " + sections[1])
	next := f.capture()
	if next.ID != b.ID || b.Freshness(next, nil) != "current" {
		t.Fatal("order changed snapshot")
	}
	f.cardSHA = strings.Repeat("e", 40)
	next = f.capture()
	if next.ID == b.ID || next.Subjects[1].Digest != z.Digest || b.Freshness(next, nil) != "changed" {
		t.Fatal("revision not isolated")
	}
}

func TestT54_CrossService(t *testing.T) {
	b := fixture(t).capture()
	ids := []string{"contacts", "exports"}
	revs := map[string]string{"contacts": card, "exports": export}
	if b.CheckObservation(b.ID, ids, revs, "satisfied") != "satisfied" || b.CheckObservation("other", ids, revs, "satisfied") != "invalid" {
		t.Fatal("snapshot binding")
	}
	for _, bad := range []map[string]string{
		{"contacts": card, "exports": card}, {"contacts": card}, {"contacts": card, "exports": export, "third": base},
		{"contacts": export, "exports": card},
	} {
		if b.CheckObservation(b.ID, ids, bad, "violated") != "invalid" {
			t.Fatal(bad)
		}
	}
}

func TestT38_MissingPR(t *testing.T) {
	f := fixture(t)
	f.write(strings.Replace(f.manifest, "base: origin/main\n    head: feature/card", "remote_id: contacts-github\n    pr: 10", 1))
	before := f.capture()
	f.missing = true
	b := f.capture()
	a, _ := b.Subject("contacts")
	z, _ := b.Subject("exports")
	if a.Snapshot == nil || z.Snapshot != nil || !strings.Contains(z.Reason, "exports-github#248") || before.Freshness(b, nil) != "unknown" {
		t.Fatal(b.Subjects)
	}
	if _, ok := b.File("exports", "main.go"); ok {
		t.Fatal("fallback to first PR")
	}
	r := evaluate(b)
	if r.Exit != 20 || len(r.Findings) != 0 || r.Criteria[0].Status != "passed" || r.Criteria[1].Status != "not_verified" ||
		r.Obligations[1].Status != "not_verified" || a.ScopeStatus([]string{r.Obligations[0].Status}) != "passed" ||
		z.ScopeStatus([]string{r.Obligations[1].Status}) != "incomplete" {
		t.Fatal(r)
	}
}

func TestT25_BundlePRChanged(t *testing.T) {
	f := fixture(t)
	f.moved = true
	b, err := f.reader.Capture(t.Context(), f.file)
	if !errors.Is(err, pr.ErrChanged) || !strings.Contains(err.Error(), "exports-github#248") || b.ID != "" {
		t.Fatal(b, err)
	}
	f.moved = false
	f.missingObject = true
	s, _ := f.capture().Subject("exports")
	if s.Snapshot != nil || s.Reason == "" || s.PR == nil || s.PR.HeadSHA != export {
		t.Fatal(s)
	}
}

func TestT66_BundleOffline(t *testing.T) {
	f := fixture(t)
	f.reader.Privacy.Network = "offline"
	b := f.capture()
	if len(f.attempts) != 0 || b.Subjects[0].Snapshot == nil || b.Subjects[1].Snapshot != nil || b.Subjects[1].Reason == "" {
		t.Fatal(f.attempts, b)
	}
}

func TestT54_BundlePreflight(t *testing.T) {
	f := fixture(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(f.reader.Roots[0], "escape")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{
		{"id: exports", "id: contacts"}, {"id: exports", "id: ../exports"}, {"version: 1", "version: 2"},
		{"pr: 248", "pr: 0"}, {"pr: 248", "pr: 1\n    base: main"}, {"required: true", "required: true\n    command: whoami"},
		{"repo: ./services/exports", "repo: ../outside"}, {"services/exports", "services/escape"},
		{"head: feature/card", "head: --help"}, {"remote_id: exports-github", "remote_id: unknown"},
		{"pr: 248", "pr: 248\n    pr: 249"},
	} {
		f.write(strings.Replace(f.manifest, bad[0], bad[1], 1))
		if _, err := f.reader.Capture(t.Context(), f.file); err == nil || len(f.attempts) != 0 {
			t.Fatal(bad, err, f.attempts)
		}
	}
	f.wrongURL = true
	f.write(strings.Replace(f.manifest, "base: origin/main\n    head: feature/card", "remote_id: contacts-github\n    pr: 10", 1))
	if _, err := f.reader.Capture(t.Context(), f.file); err == nil || len(f.attempts) != 0 {
		t.Fatal(err, f.attempts)
	}
}

//go:build sandbox

package checks

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Shemistan/taskcheck/internal/demo"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

const repeatSandbox = "go test -tags sandbox -count=1 -timeout 20m -v ./internal/checks -run Live"

func liveRunner(t *testing.T, repeat string) Runner {
	t.Helper()
	client, err := dockerapi.New(t.Context(), "")
	if errors.Is(err, dockerapi.ErrUnavailable) {
		t.Skipf("%v; retry: %s", err, repeat)
	}
	if err != nil {
		t.Fatal(err)
	}
	p, err := BuildProbe(t.Context(), client.Arch)
	if err != nil {
		t.Fatal(err)
	}
	return Runner{Engine: client, Arch: client.Arch, Store: fileStore(t), Probe: p}
}

func snapshot(t *testing.T, p CompiledScenario, variant string) Env {
	t.Helper()
	repo, err := demo.Generate(t.Context(), os.DirFS("../../testdata/projects"), p.Service, variant)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(repo.Path); err != nil {
			t.Error(err)
		}
	})
	env := environment(p)
	env.SnapshotDir = t.TempDir()
	// gobuild only accepts a sanitized export, never Git metadata.
	err = fs.WalkDir(os.DirFS(repo.Path), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if path == ".git" {
			return fs.SkipDir
		}
		target := filepath.Join(env.SnapshotDir, path)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("unsafe demo file")
		}
		data, err := os.ReadFile(filepath.Join(repo.Path, path))
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	env.SnapshotID, env.Revision = repo.SHA, repo.SHA
	env.Revisions[p.Subject] = repo.SHA
	for _, id := range p.Units {
		env.Units[id] = evidence.Unit{Revision: repo.SHA}
	}
	return env
}

func TestT21_T45_T57_T69_T73_T74_Live(t *testing.T) {
	runner := liveRunner(t, repeatSandbox)
	for _, tc := range []struct {
		c       *catalog
		variant string
		defects []string
	}{
		{contacts.catalog(), "topic-a", []string{"export"}}, {contacts.catalog(), "topic-b", nil},
		{contacts.authorized(), "topic-b", nil}, {members.authorized(), "topic-b", nil},
		{members.catalog(), "topic-a", []string{"export"}}, {members.catalog(), "topic-b", nil},
		{orders(), "topic-a", []string{"csv0"}}, {orders(), "topic-b", nil}, {orders(), "topic-c", []string{"json0", "csv0"}},
		{learning(), "topic-a", []string{"progress", "again"}}, {learning(), "topic-b", nil},
		{learning(), "topic-c", []string{"still", "denied"}}, {learning(), "topic-d", []string{"private"}},
	} {
		t.Run(tc.c.plan.Service+"/"+tc.variant, func(t *testing.T) {
			r := runner
			p := tc.c.compile(t, &r)
			env := snapshot(t, p, tc.variant)
			obs, ev := r.Run(t.Context(), p, env)
			if len(obs) != len(p.Assertions) || len(ev) != len(obs) {
				t.Fatalf("incomplete execution: %+v", obs)
			}
			for _, o := range obs {
				want := "satisfied"
				for _, id := range tc.defects {
					if o.Assertion == id {
						want = "violated"
					}
				}
				if !o.Domain().Verified || o.Environment.Isolation != "oci" || o.Result != want {
					t.Errorf("want %s on %s: %+v", want, o.Assertion, o)
				}
				t.Log(o.Criterion, o.Assertion, o.Result, o.Actual.Missing, o.Actual.Extra)
			}
		})
	}
}

func TestT36_T51_Live(t *testing.T) {
	r := liveRunner(t, repeatSandbox)
	r.Test = &GoTest{Subject: "main", Service: "contacts", Unit: "app", Check: "tests", Obligation: "export", Criterion: "AC-02", Package: ".", Name: "TestExport", Seconds: 30}
	p := r.Test.Plan()
	env := snapshot(t, p, "topic-g")
	broken := snapshot(t, p, "topic-f")
	broken.Sample = "control"
	env.Controls = []Control{{Env: broken, Expected: map[string]string{"executed": "violated"}}}
	obs, ev := r.Run(t.Context(), p, env)
	results(t, obs, "satisfied", "not_observed")
	if len(ev) != 2 || obs[1].ReasonCode != "sensitivity_unverified" || obs[1].Actual.Count != 1 {
		t.Fatal(obs)
	}
}

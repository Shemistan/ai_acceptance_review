//go:build sandbox

package m4

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

const retry = "go test -count=1 -v -tags sandbox ./internal/checks/m4 -run Live"

func live(t *testing.T) (Runner, Target, *localEngine) {
	t.Helper()
	e, err := connect(t.Context(), "")
	if errors.Is(err, dockerapi.ErrUnavailable) {
		t.Skipf("%v; retry: %s", err, retry)
	}
	if err != nil {
		t.Fatal(err)
	}
	r, target, _ := setup(t)
	target.RunID, target.Attempt = rand.Text(), rand.Text()
	r.Engine, r.Now = e, time.Now
	return r, target, e
}

func requireLive(t *testing.T, got Result, want string) {
	t.Helper()
	if got.Status != want || got.Observation.CleanupFailed || got.Observation.Environment.Isolation != "oci" ||
		got.Observation.Verified != (want == "satisfied" || want == "violated") {
		t.Fatalf("want %s: %+v", want, got.Observation)
	}
}

func TestT22_LivePostgreSQL(t *testing.T) {
	r, target, e := live(t)
	var img struct{ ID string }
	err := e.request(t.Context(), "GET", "/images/postgres:16/json", nil, &img)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("local postgres:16 absent; retry: %s", retry)
	}
	if err != nil || !sandbox.ValidDigest(img.ID) {
		t.Fatalf("inspect postgres:16: %v", err)
	}
	e.postgres = img.ID
	for _, tc := range []struct{ name, want string }{{"ok", "satisfied"}, {"bad migration", "violated"}, {"bad rollback", "violated"}} {
		t.Run(tc.name, func(t *testing.T) {
			p := migration(img.ID)
			switch tc.name {
			case "bad migration":
				p.Up = "UPDATE items SET id=3; ALTER TABLE items ADD CONSTRAINT positive CHECK (id>0)"
			case "bad rollback":
				p.Down = "ALTER TABLE items DROP CONSTRAINT positive"
			}
			target.Attempt = rand.Text()
			target.Units["app"] = evidence.Unit{Revision: "head", Digest: p.Digest()}
			requireLive(t, r.PostgreSQL(t.Context(), target, p), tc.want)
		})
	}
}

func TestT56_LiveMutation(t *testing.T) {
	r, target, e := live(t)
	target.Timeout = 6 * time.Minute
	original, err := (gobuild.Builder{}).Build(t.Context(), gobuild.Request{Snapshot: maskDir, Package: ".", Test: true, Arch: e.Arch})
	if err != nil {
		t.Fatal(err)
	}
	target.Units["app"] = evidence.Unit{Revision: "head", Digest: original.Digest}
	for _, tc := range []struct{ name, want string }{{"TestStrong", "detected"}, {"TestWeak", "survived"}} {
		target.Attempt = rand.Text()
		p := maskPatch(tc.name)
		p.Enabled = true
		result := r.Mutate(t.Context(), target, p, maskFiles(t))
		if result.Outcome != tc.want || result.Environment.Isolation != "oci" || result.CleanupFailed {
			t.Fatal(result)
		}
	}
}

func buildCLI(t *testing.T, arch string, defect bool) gobuild.Binary {
	t.Helper()
	dir := t.TempDir()
	src, err := os.ReadFile("../../../runners/fixtures/cli/main.go")
	if err != nil {
		t.Fatal(err)
	}
	if defect {
		src = bytes.Replace(src, []byte("defective = false"), []byte("defective = true"), 1)
	}
	for name, data := range map[string][]byte{"main.go": src, "go.mod": []byte("module example.test/cli\n\ngo 1.27.5\n")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := (gobuild.Builder{}).Build(t.Context(), gobuild.Request{Snapshot: dir, Package: ".", Arch: arch})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestT87_LiveCLI(t *testing.T) {
	r, target, e := live(t)
	for _, tc := range []struct{ name, want string }{{"ok", "satisfied"}, {"duplicate", "violated"}, {"foreign", "invalid"}} {
		t.Run(tc.name, func(t *testing.T) {
			b := buildCLI(t, e.Arch, tc.name == "duplicate")
			target.Attempt = rand.Text()
			target.Units["app"] = evidence.Unit{Revision: "head", Digest: b.Digest}
			if tc.name == "foreign" {
				target.Units["app"] = evidence.Unit{Revision: "head", Digest: digest([]byte("other"))}
			}
			// Prepare a pinned runner outside the execution job. It must survive
			// runner cleanup and is removed only by its owning preparation job.
			l := sandbox.Labels{RunID: target.RunID, JobID: rand.Text(), Created: time.Now()}
			defer func() {
				if err := sandbox.Cleanup(e, l); err != nil {
					t.Error(err)
				}
			}()
			id, err := e.BuildImageFromScratch(t.Context(), b.Data, l)
			if err != nil {
				t.Fatal(err)
			}
			e.external = id
			requireLive(t, r.External(t.Context(), target, cli(id)), tc.want)
			if ok, err := e.ImagePresent(t.Context(), id); err != nil || !ok {
				t.Fatal("prebuilt image removed")
			}
		})
	}
}

func TestT22_LivePerformance(t *testing.T) {
	r, target, e := live(t)
	b := buildCLI(t, e.Arch, false)
	target.Units["app"] = evidence.Unit{Revision: "head", Digest: b.Digest}
	base := target.Binding.Clone()
	base.Sample, base.SnapshotID, base.Revision, base.Revisions[base.Subject] = "base", "old", "previous", "previous"
	base.Units["app"] = evidence.Unit{Revision: "previous", Digest: b.Digest}
	p := Performance{Baseline: base, Base: b, Candidate: b, Args: []string{`{"message":"describe","protocol_version":"external-runner-v1","runner_id":"fixture-cli"}`}, Warmup: 1, Repeats: 2, MaxLatency: time.Nanosecond}
	requireLive(t, r.Measure(t.Context(), target, p), "violated")
}

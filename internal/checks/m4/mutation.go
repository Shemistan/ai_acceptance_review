package m4

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

// Mutation is one approved literal substitution in the sanitized snapshot.
// The pre-mutation test executable is pinned by Target.Units[Unit].Digest.
type Mutation struct {
	Enabled                                  bool
	File, Before, After, Package, Test, Arch string
}

// MutationResult deliberately has no conversion to a candidate observation.
type MutationResult struct {
	RunID, Attempt, ParentSnapshot, Snapshot, Sample, Test string
	Outcome, ReasonCode                                    string
	OriginalDigest, MutantDigest                           string
	Original, Environment                                  evidence.Environment
	CleanupFailed                                          bool
}

var testName = regexp.MustCompile(`^Test[A-Za-z0-9_]+$`)

func (r Runner) Mutate(ctx context.Context, t Target, p Mutation, files map[string][]byte) (result MutationResult) {
	result = MutationResult{RunID: t.RunID, Attempt: t.Attempt, ParentSnapshot: t.SnapshotID, Sample: "mutant", Test: p.Test}
	fail := func(outcome, code string) { result.Outcome, result.ReasonCode = outcome, code }
	if !p.Enabled {
		fail("disabled", "policy_denied")
		return
	}
	labels := sandbox.Labels{RunID: t.RunID, JobID: t.Attempt, Created: r.now()}
	if !t.valid() || labels.Validate() != nil || t.Sample != "candidate" || !testName.MatchString(p.Test) ||
		p.Package == "" || !fs.ValidPath(p.File) || !strings.HasSuffix(p.File, ".go") || strings.HasSuffix(p.File, "_test.go") ||
		p.Before == "" || p.Before == p.After || len(p.After) > 1<<20 || bytes.Count(files[p.File], []byte(p.Before)) != 1 {
		fail("invalid", "binding_mismatch")
		return
	}
	env := r.environment()
	if env.Isolation == "none" {
		fail("not_observed", "isolation_unavailable")
		return
	}
	switch e := r.Engine.(type) {
	case *dockerapi.Client:
		p.Arch = e.Arch
	case *localEngine:
		p.Arch = e.Arch
	}
	if r.Builder == nil {
		r.Builder = gobuild.Builder{}
	}
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	defer func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			fail("timeout", "limit_reached")
		} else if ctx.Err() != nil {
			fail("not_observed", "environment_error")
		}
	}()
	dir, err := os.MkdirTemp("", "taskcheck-mutant-*")
	if err != nil {
		fail("not_observed", "environment_error")
		return
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			result.CleanupFailed = true
		}
	}()
	if len(files) > 50000 {
		fail("invalid", "limit_reached")
		return
	}
	remaining := 128 << 20
	for name, data := range files {
		remaining -= len(data)
		if remaining < 0 || !fs.ValidPath(name) || strings.Contains(name, "\\") || policy.Excluded(name, nil) || strings.Count(name, "/") > 64 {
			fail("invalid", "binding_mismatch")
			return
		}
		path := filepath.Join(dir, name)
		if ctx.Err() != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil {
			fail("not_observed", "environment_error")
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fail("invalid", "binding_mismatch")
			return
		}
		_, err = f.Write(data)
		if errors.Join(err, f.Close()) != nil {
			fail("not_observed", "environment_error")
			return
		}
	}
	defer func() {
		if sandbox.Cleanup(r.Engine, labels) != nil {
			result.CleanupFailed = true
		}
	}()
	j := job{Runner: r, Target: t, labels: labels}
	for _, mutant := range []bool{false, true} {
		if mutant {
			patched := bytes.Replace(files[p.File], []byte(p.Before), []byte(p.After), 1)
			if os.WriteFile(filepath.Join(dir, p.File), patched, 0600) != nil {
				fail("not_observed", "environment_error")
				return
			}
			result.Snapshot = domain.Digest([]string{t.SnapshotID, p.File, digest(patched)})
		}
		b, err := r.Builder.Build(ctx, gobuild.Request{Snapshot: dir, Package: p.Package, Arch: p.Arch, Test: true})
		if err != nil {
			fail("build_error", "environment_error")
			return
		}
		if !validBinary(b, evidence.Unit{Digest: b.Digest}) || !mutant && b.Digest != t.Units[t.Unit].Digest ||
			mutant && (b.Toolchain != result.Original.Toolchain || b.Digest == result.OriginalDigest) {
			fail("invalid", "binding_mismatch")
			return
		}
		image, err := r.Engine.BuildImageFromScratch(ctx, b.Data, labels)
		if err != nil || !sandbox.ValidDigest(image) {
			fail("not_observed", "environment_error")
			return
		}
		env.ImageDigest, env.Toolchain, env.BuildLocation = image, b.Toolchain, "host"
		if mutant {
			result.MutantDigest, result.Environment = b.Digest, env
		} else {
			result.OriginalDigest, result.Original = b.Digest, env
		}
		args := append(gobuild.TestArgs(), "-test.run=^"+p.Test+"$")
		out, stderr, exit, err := j.invoke(ctx, j.spec(image, args...))
		if err != nil {
			fail("not_observed", "environment_error")
			return
		}
		report, err := gobuild.ParseTestOutput(p.Package, out)
		if err != nil || report.Cached || bytes.Contains(stderr, []byte("(cached)")) || len(report.Tests) != 1 || report.Tests[0].Name != p.Test {
			fail("invalid", "test_bug")
			return
		}
		switch {
		case report.Tests[0].Status == "pass" && exit == 0:
			if mutant {
				fail("survived", "")
			}
		case mutant && report.Tests[0].Status == "fail" && exit == 1:
			fail("detected", "")
		default:
			fail("not_observed", "test_bug")
			return
		}
	}
	return
}

package checks

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/checks/testdiff"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// GoTest describes a trusted selection, not a command line. A test result is
// a measurement of this test, never independent proof of application behavior.
type GoTest struct {
	Subject, Service, Unit, Check, Obligation, Criterion string
	Package, Name                                        string
	Seconds                                              int
}

// Plan is separate because service_scenario v1 has no test-output surface.
func (t GoTest) Plan() CompiledScenario {
	s := scenario.Scenario{
		ID: t.Check, Check: t.Check, Subject: t.Subject, Service: t.Service, Units: []string{t.Unit},
		Fixture: "test-process", Principal: "test",
		Actions: []scenario.Action{{ID: "run", Operation: "go-test"}},
		Assertions: []scenario.Assertion{{
			ID: "executed", Obligation: t.Obligation, Criterion: t.Criterion, Surface: "go-test",
			Actual: scenario.Ref{Ref: "run.pass"}, Expected: true, Comparator: "test_pass_v1", Version: 1,
		}},
	}
	return scenario.Compiled{Scenario: s, Digest: domain.Digest([]any{"go-test-v1", t, s})}
}

var testName = regexp.MustCompile(`^Test[A-Za-z0-9_]+$`)

func (t GoTest) valid(p CompiledScenario) bool {
	return t.Seconds > 0 && t.Seconds <= 3600 && t.Package != "" && t.Check != "" && t.Obligation != "" && t.Criterion != "" && testName.MatchString(t.Name) && domain.Digest(t.Plan()) == domain.Digest(p)
}

func (a *attempt) tests(ctx context.Context, s *stand) outcome {
	t := a.Test
	s.spec.Args = append(gobuild.TestArgs(), "-test.run=^"+regexp.QuoteMeta(t.Name)+"$")
	c, err := s.engine.Run(ctx, s.spec)
	if err != nil {
		return gap("environment_error")
	}
	if a.environment.Isolation == "oci" {
		a.environment.Execution = "real"
	}
	exit, err := c.Wait(ctx)
	if err != nil {
		return gap("environment_error")
	}
	stdout, stderr, err := c.Logs(ctx)
	if err != nil {
		return gap("environment_error")
	}
	report, err := gobuild.ParseTestOutput(t.Package, stdout)
	out := gap("test_bug")
	out.expected = "fresh pass"
	out.facts.Package = t.Package
	out.facts.TestDigest = t.fingerprint(a.env.SnapshotDir)
	out.facts.Exit = &exit
	out.facts.Cached = report.Cached || bytes.Contains(stderr, []byte("(cached)")) || bytes.Contains(stdout, []byte("(cached)"))
	out.facts.Count = report.Executed()
	var statuses []string
	skipped := false
	for _, test := range report.Tests {
		if test.Name != t.Name && !strings.HasPrefix(test.Name, t.Name+"/") {
			return invalid("test_bug")
		}
		name := test.Name
		if name != t.Name || policy.Sensitive(name) {
			name = t.Name + "/[redacted]"
		}
		out.facts.Tests = append(out.facts.Tests, evidence.Test{Name: name, Status: test.Status})
		if test.Name == t.Name {
			statuses = append(statuses, test.Status)
		}
		skipped = skipped || test.Status == "skip"
	}
	switch {
	case err != nil || len(statuses) > 1:
		out.result = "invalid"
	case out.facts.Cached:
		out.code = "cached"
	case skipped:
		out.code = "skipped"
	case report.Executed() == 0 || len(statuses) == 0:
		out.code = "no_tests"
	case exit == 0 && statuses[0] == "pass" && !slices.ContainsFunc(report.Tests, func(v gobuild.Test) bool { return v.Status != "pass" }):
		out.result, out.code = "satisfied", ""
	case exit == 1 && statuses[0] == "fail":
		out.result, out.code = "violated", "test_failure"
	default:
		out.code = "environment_error"
	}
	if out.facts.TestDigest == "" && (out.result == "satisfied" || out.result == "violated") {
		out.result, out.code = "not_observed", "test_bug"
	}
	a.results["executed"] = out
	return outcome{}
}

// The successful build has already rejected links, special files and paths
// outside the sanitized snapshot. Read only the selected package's test files.
func (t GoTest) fingerprint(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	pkg := filepath.Clean(t.Package)
	entries, err := fs.ReadDir(root.FS(), pkg)
	if err != nil {
		return ""
	}
	files := map[string][]byte{}
	remaining := int64(8 << 20)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		name := filepath.Join(pkg, entry.Name())
		if policy.Excluded(name, nil) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > remaining {
			return ""
		}
		data, err := root.ReadFile(name)
		if err != nil || int64(len(data)) != info.Size() {
			return ""
		}
		remaining -= info.Size()
		files[name] = data
	}
	return testdiff.SelectedGo(files, t.Name)
}

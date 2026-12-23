package policy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
)

func TestOwnerRegistry(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	data, err := os.ReadFile("../../testdata/config/policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "taskcheck", "policies")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(raw []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "course-access.yaml"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(data)
	p, err := Load(t.Context(), "course-access")
	if err != nil {
		t.Fatal(err)
	}
	when := p.Rules[0].When
	facts := Conditions{Services: []string{"learning"}, Areas: []string{"ui", "authz"}, Paths: []string{"src/old.go", "pkg/new.go"}}
	if !when.Matches(facts) {
		t.Fatal("missing matching rule")
	}
	when.Paths = []string{"**/src/**/old.go"}
	if !when.Matches(facts) {
		t.Fatal("rename source ignored")
	}
	when.Operations = []string{"unknown"}
	if when.Matches(facts) {
		t.Fatal("AND required")
	}
	write([]byte(strings.Replace(string(data), "[authz]", "[]", 1)))
	if _, err := Load(t.Context(), "course-access"); err == nil {
		t.Fatal("empty condition accepted")
	}
	if _, err := Load(t.Context(), "../other"); err == nil {
		t.Fatal("untrusted path accepted")
	}
	allowed := []string{"one"}
	if !slices.Equal(Intersect(allowed, nil), allowed) || len(Intersect(allowed, []string{})) != 0 || len(Intersect(allowed, []string{"two"})) != 0 {
		t.Fatal("permissions expanded")
	}
}

func TestProjectCannotGrantAccess(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	user := config.Defaults()
	user.Privacy.AllowedProfiles = []string{"owner"}
	user.Privacy.Network = "offline"
	user.Checks.Allowed = []string{"approved"}
	user.Limits.MaxCost = new(1.0)
	file, err := projectFile(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("version: 1\nlimits: {parallel: 8, max_calls: 3, run_timeout: 5m, max_cost_usd: 9}\nprivacy: {allowed_profiles: [], network: allowlist, host_output: full}\nchecks: {mode: sandbox, allowed: [approved, other]}\n")
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Effective(t.Context(), repo, user)
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.MaxCalls != 3 || c.Limits.Parallel != 1 || c.Limits.RunTimeout != "5m" || *c.Limits.MaxCost != 1 || *user.Limits.MaxCost != 1 ||
		c.Privacy.Network != "offline" || len(c.Privacy.AllowedProfiles) != 0 || c.Privacy.HostOutput != "deny" || c.Checks.Mode != "off" || !slices.Equal(c.Checks.Allowed, user.Checks.Allowed) {
		t.Fatalf("rights expanded: %+v", c)
	}
}

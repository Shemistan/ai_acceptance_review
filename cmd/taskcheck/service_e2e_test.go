package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/demo"
	"github.com/Shemistan/taskcheck/internal/runner"
)

// TestE2E_T80_ServiceOnboarding drives the real CLI dispatcher on a generated
// project without a profile and without a TTY: discover → init --service →
// validate. The draft grants no rights; nothing in the checkout changes.
func TestE2E_T80_ServiceOnboarding(t *testing.T) {
	repo, err := demo.Generate(t.Context(), os.DirFS("../../testdata/projects"), "orders", "base")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	before := gitState(t, repo.Path)
	call := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(t.Context(), args, strings.NewReader(""), &stdout, &stderr, runner.Local{})
		return code, stdout.String(), stderr.String()
	}

	code, out, errText := call("discover", "--repo", repo.Path, "--format", "json")
	if code != 0 || !json.Valid([]byte(out)) {
		t.Fatalf("discover: %d %s %s", code, out, errText)
	}

	draft := filepath.Join(t.TempDir(), "service draft.yaml")
	code, out, errText = call("init", "--service", "--repo", repo.Path, "--out", draft, "--id", "no-such-app", "--non-interactive")
	if code != 2 || !regexp.MustCompile(`app-[0-9a-f]+`).MatchString(errText+out) {
		t.Fatalf("unknown --id must list the choice: %d %s %s", code, out, errText)
	}
	if _, err := os.Stat(draft); err == nil {
		t.Fatal("draft written for an unknown id")
	}
	code, out, errText = call("init", "--service", "--repo", repo.Path, "--out", draft, "--non-interactive")
	if code != 0 || !strings.Contains(out+errText, "Не заполнено") {
		t.Fatalf("init --service: %d %s %s", code, out, errText)
	}
	if _, err := os.Stat(draft); err != nil {
		t.Fatalf("draft not written: %v", err)
	}
	// An unfilled draft is not an approvable contract: validation reports errors.
	code, out, errText = call("service", "validate", "--file", draft)
	if code != 2 {
		t.Fatalf("validate of an unfilled draft: %d %s %s", code, out, errText)
	}
	code, _, _ = call("service", "approve", "--file", draft)
	if code == 0 {
		t.Fatal("unfilled draft approved")
	}
	if after := gitState(t, repo.Path); after != before {
		t.Fatalf("checkout changed:\n%s\n---\n%s", before, after)
	}
}

func gitState(t *testing.T, dir string) string {
	t.Helper()
	var b bytes.Buffer
	for _, args := range [][]string{{"status", "--porcelain", "--untracked-files=all"}, {"rev-parse", "HEAD"}} {
		res, err := runner.Local{}.Run(t.Context(), dir, "git", nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(res)
	}
	return b.String()
}

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/runner"
)

type spy struct{ git, providers, network, sandbox, other int }

func (s *spy) RoundTrip(*http.Request) (*http.Response, error) {
	s.network++
	return nil, errors.New("offline")
}
func (s *spy) Run(ctx context.Context, dir, name string, in []byte, args ...string) ([]byte, error) {
	switch name {
	case "git":
		s.git++
		if len(args) > 6 && slices.Contains([]string{"rev-parse", "ls-tree", "cat-file", "ls-files", "merge-base"}, args[6]) {
			return (runner.Local{}).Run(ctx, dir, name, in, args...)
		}
		s.other++
	case "docker", "podman":
		s.sandbox++
	case "claude", "codex":
		s.providers++
	case "curl", "gh", "wget":
		s.network++
	default:
		s.other++
	}
	return nil, errors.New("unexpected process")
}

func TestCLIConflicts(t *testing.T) {
	for _, line := range []string{
		"plan --task - --scope staged --base main",
		"review --task x --scope worktree --head HEAD",
		"review --scope staged --pr 1 --jira X",
		"review --pr 1 --head x --task t",
		"plan --pr 1 --base x --task t",
		"plan --task t --bundle b --scope worktree",
		"review --bundle b --repo . --task t",
		"review --bundle b --base main --task t",
		"review --bundle b --pr 2 --task t",
		"review --diff-only --task -",
		"plan --diff-only --jira X",
		"plan --diff-only --contract x",
		"review --diff-only --plan P",
		"review --plan P --mode auto",
		"review --plan P --task -",
		"plan --explain --dry-run --task t",
		"plan --dry-run --revise P --patch p",
		"plan --revise P --patch p --explain",
		"plan --revise P",
		"plan --patch p --task t",
		"plan --task - --task - --scope worktree",
		"plan --scope worktree",
		"plan --task t --scope other",
		"plan --task t --scope staged --include-untracked",
		"plan --task t --max-calls 0",
		"plan --task t --timeout 0s",
		"status R --format fix-prompt",
		"report R --format fix-prompt",
		"report R --format fix-prompt --finding X --finding Y",
		"report R --format fix-prompt --finding X,Y",
		"report R --format json --finding X",
		"review --task t --format fix-prompt",
		"review --task t --unexpected",
		"review --task t --reviewers a,a",
		"plan --task t --format json --bogus",
	} {
		t.Run(line, func(t *testing.T) {
			proc := &spy{}
			var out, diag bytes.Buffer
			in := strings.NewReader("unread")
			args := strings.Fields(line)
			if _, err := parse(args); err == nil {
				t.Fatal("conflict accepted")
			}
			if code := run(t.Context(), args, in, &out, &diag, proc); code != 2 || diag.Len() == 0 || in.Len() != 6 || *proc != (spy{}) {
				t.Fatalf("%d %s %+v", code, diag.String(), proc)
			}
		})
	}
}

func TestCLICommands(t *testing.T) {
	for _, line := range []string{
		"init", "init --service --repo . --out draft", "service approve --file draft", "service validate --file draft", "service probe --id x",
		"requirements approve --task t", "profiles list", "configure", "doctor --live lead",
		"plan --revise P --patch file", "plan --task t --explain", "review --plan P", "review --jira APP-312 --pr 248 --mode hybrid --checks sandbox",
		"review --task t --bundle b", "review --diff-only --head HEAD --base main", "review --task - --scope staged --mode matrix --orchestrator lead --reviewers a,b --max-parallel 3",
		"status R --format json", "status --request-id action-1", "report R --format fix-prompt --finding F-003", "cancel R", "resume R --retry-unknown",
		"recheck R --head HEAD --full", "eval --suite s --live", "feedback R F-003 --decision false-positive --reason x", "feedback R --assertion id --decision wrong-scenario --reason x",
		"stats --by role,profile", "memory list", "memory approve X", "memory forget X", "purge --run R",
	} {
		t.Run(line, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(t.Context(), strings.Fields(line), nil, &stdout, &stderr, &spy{})
			if code != 2 || !strings.Contains(stderr.String(), "unsupported") {
				t.Fatalf("%d %s", code, stderr.String())
			}
			if strings.Contains(line, "--format json") && !json.Valid(stdout.Bytes()) {
				t.Fatal(stdout.String())
			}
		})
	}
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TASKCHECK_CHILD", "")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	put("go.mod", "module example.test\n")
	put("web/package.json", `{"scripts":{"test":"touch executed"}}`)
	put("web/playwright.config.js", "throw new Error('must never load')")
	put(".taskcheck/config.yaml", "version: INVALID\n")
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	put("handler.go", "package main\n")
	git("add", ".")
	put("handler.go", "package main // local\n")
	put("untracked", "not included")
	return dir
}

func hashes(t *testing.T, dir string) [2][32]byte {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	var tree bytes.Buffer
	err = filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Name() == ".git" {
			return filepath.SkipDir
		}
		if !e.IsDir() {
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			fmt.Fprintf(&tree, "%q %x\n", name, sha256.Sum256(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return [2][32]byte{sha256.Sum256(tree.Bytes()), sha256.Sum256(index)}
}

type onceReader struct{ calls int }

func (r *onceReader) Read(p []byte) (int, error) {
	r.calls++
	if r.calls > 1 {
		return 0, errors.New("stdin already consumed")
	}
	return copy(p, "Проверить API и доступ к CSV CONTROL_MARKER"), io.EOF
}

func TestT02_DryRunIsLocal(t *testing.T) {
	dir := repo(t)
	before := hashes(t, dir)
	proc := &spy{}
	orig := http.DefaultTransport
	http.DefaultTransport = proc
	t.Cleanup(func() { http.DefaultTransport = orig })
	var previous string
	for _, explicit := range []bool{true, false} {
		args := []string{"plan", "--repo", dir, "--scope", "worktree", "--task", "-", "--max-calls", "2", "--format", "json"}
		if explicit {
			args = append(args, "--dry-run")
		}
		in := &onceReader{}
		var out, diag bytes.Buffer
		code := run(t.Context(), args, in, &out, &diag, proc)
		if code != 0 || diag.Len() != 0 || in.calls != 1 {
			t.Fatalf("%d %s %d", code, diag.String(), in.calls)
		}
		var p app.Preview
		if err := json.Unmarshal(out.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if !p.DryRun || p.Usage.Deficit == 0 || p.Usage.USD != nil || !slices.Contains(p.Roles, "backend-developer") || !slices.Contains(p.Roles, "security-engineer") || strings.Contains(out.String(), "CONTROL_MARKER") {
			t.Fatal(out.String())
		}
		if previous != "" && previous != out.String() {
			t.Fatal("implicit plan differs")
		}
		previous = out.String()
	}
	var out, diag bytes.Buffer
	if code := run(t.Context(), []string{"plan", "--pr", "24", "--jira", "X"}, nil, &out, &diag, proc); code != 0 || !strings.Contains(out.String(), "jira") || !strings.Contains(out.String(), "pr:") {
		t.Fatal(out.String(), diag.String())
	}
	if proc.git == 0 || proc.network+proc.providers+proc.sandbox+proc.other != 0 {
		t.Fatalf("external call: %+v", proc)
	}
	if hashes(t, dir) != before {
		t.Fatal("tree or index changed")
	}
}

func TestLocalDiscovery(t *testing.T) {
	dir := repo(t)
	before := hashes(t, dir)
	var out, diag bytes.Buffer
	proc := &spy{}
	if run(t.Context(), []string{"discover", "--format", "json", "--repo", dir}, nil, &out, &diag, proc) != 0 {
		t.Fatal(diag.String())
	}
	var d discovery.Result
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Units) != 2 || d.Units[0].Stack != "go" || d.Units[1].Stack != "js" || len(d.Executed) > 0 || hashes(t, dir) != before || proc.other != 0 {
		t.Fatal(d)
	}
}

func TestServiceCodes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TASKCHECK_CHILD", "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := run(ctx, []string{"doctor"}, nil, io.Discard, io.Discard, &spy{}); code != 130 {
		t.Fatal(code)
	}
	if code := run(t.Context(), []string{"plan", "--task", filepath.Join(t.TempDir(), "missing"), "--scope", "staged"}, nil, io.Discard, io.Discard, &spy{}); code != 3 {
		t.Fatal(code)
	}
	if code := run(t.Context(), []string{"plan", "--jira", "X", "--pr", "1", "--out", t.TempDir()}, nil, io.Discard, io.Discard, &spy{}); code != 4 {
		t.Fatal(code)
	}
}

func TestT02_LocalFileAndEmptyChanges(t *testing.T) {
	dir := repo(t)
	path := filepath.Join(t.TempDir(), "task.txt")
	if err := os.WriteFile(path, []byte("Кнопка должна соответствовать макету"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][]string{{"--scope", "staged"}, {"--base", "HEAD", "--head", "HEAD"}} {
		before := hashes(t, dir)
		args := append([]string{"plan", "--repo", dir, "--task", path, "--format=json"}, scope...)
		var out, diag bytes.Buffer
		if code := run(t.Context(), args, nil, &out, &diag, &spy{}); code != 0 {
			t.Fatalf("exit %d: %s", code, diag.String())
		}
		var preview app.Preview
		if err := json.Unmarshal(out.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(preview.Roles, "ux-designer") || !slices.Contains(preview.Roles, "frontend-developer") || len(preview.Sources) != 1 || len(preview.Sources[0].Digest) != 64 || before != hashes(t, dir) {
			t.Fatal(preview)
		}
	}
}

type toolProbe struct{ t *testing.T }

func (p toolProbe) Run(_ context.Context, _, name string, in []byte, args ...string) ([]byte, error) {
	if len(in) != 0 {
		p.t.Fatal("unexpected input")
	}
	switch name + " " + strings.Join(args, " ") {
	case "git --version", "docker --version", "codex --version":
		return []byte("tool 1.2.3 PRIVATE"), nil
	case "claude --version":
		return nil, errors.New("missing")
	case "codex exec --help":
		return []byte("--json-schema --sandbox read-only"), nil
	case "docker run --help":
		return []byte("--network --read-only --memory --pids-limit --cpus"), nil
	default:
		p.t.Fatalf("unexpected call %s %v", name, args)
		return nil, nil
	}
}

func TestDoctorLocalProbes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, diag bytes.Buffer
	if code := run(t.Context(), []string{"doctor", "--format=json"}, nil, &out, &diag, toolProbe{t}); code != 0 {
		t.Fatal(code, diag.String())
	}
	var doc app.Diagnosis
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Tools) != 4 || doc.Tools[2].Version != "unavailable" || !slices.Contains(doc.Tools[3].Missing, "--json") || len(doc.Tools[1].Missing) > 0 || strings.Contains(out.String(), "PRIVATE") || !strings.Contains(doc.Limitations, "Без сети") {
		t.Fatal(doc)
	}
}

func TestValidateEffective(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, diag bytes.Buffer
	code := run(t.Context(), []string{"config", "validate", "--config", "../../testdata/config/full.yaml", "--show-effective", "--format", "json"}, nil, &out, &diag, &spy{})
	if code != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"max_calls":24`) {
		t.Fatalf("%d %s %s", code, out.String(), diag.String())
	}
}

func TestT02_ExportDoesNotModifyCheckout(t *testing.T) {
	dir := repo(t)
	before := hashes(t, dir)
	dest := filepath.Join(t.TempDir(), "preview.json")
	export := func(path string) int {
		var out, diag bytes.Buffer
		args := []string{"plan", "--diff-only", "--scope", "staged", "--repo", dir, "--format", "json", "--out", path}
		code := run(t.Context(), args, nil, &out, &diag, &spy{})
		if !json.Valid(out.Bytes()) {
			t.Fatal(out.String(), diag.String())
		}
		return code
	}
	if export(filepath.Join(dir, "report.json")) != 4 || export(dest) != 0 || export(dest) != 4 || hashes(t, dir) != before {
		t.Fatal("unsafe export")
	}
	data, err := os.ReadFile(dest)
	if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte("code_review")) {
		t.Fatal(err, string(data))
	}
	info, err := os.Stat(dest)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("report is not private")
	}
}

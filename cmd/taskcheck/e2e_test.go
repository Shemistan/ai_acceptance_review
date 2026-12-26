package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/store"
)

const contacts = "../../testdata/acceptance/contacts/"

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	repo, task, policy, answers string
	proc                        runner.Process
}

func setup(t *testing.T) fixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TASKCHECK_CHILD", "")
	t.Setenv("CI", "1")
	f := fixture{repo: t.TempDir(), task: filepath.Join(home, "task.md"), policy: filepath.Join(home, "taskcheck/policies/contacts.yaml"), answers: filepath.Join(home, "answers.json"), proc: runner.Local{}}
	write(t, f.policy, read(t, contacts+"policy.yaml"))
	write(t, f.task, read(t, contacts+"task.md"))
	write(t, f.answers, read(t, contacts+"answers.json"))
	// Only this disposable fixture has a writable Git history.
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = f.repo
		cmd.Env = []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin", "GIT_AUTHOR_NAME=Example", "GIT_COMMITTER_NAME=Example", "GIT_AUTHOR_EMAIL=demo@example.invalid", "GIT_COMMITTER_EMAIL=demo@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z"}
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, data)
		}
	}
	git("init", "-q", "-b", "fixture")
	for _, part := range []string{"base", "candidate", "fixed"} {
		paths, err := filepath.Glob(contacts + part + "/*")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			write(t, filepath.Join(f.repo, filepath.Base(path)), read(t, path))
		}
		git("add", ".")
		git("commit", "-qm", part)
		git("branch", part)
	}
	return f
}
func (f fixture) args(command string, more ...string) []string {
	a := []string{command, "--task", f.task, "--demo", f.answers, "--config", contacts + "config.yaml", "--repo", f.repo, "--base", "base", "--head", "candidate"}
	if command == "plan" {
		a = append(a, "--explain")
	}
	return append(a, more...)
}
func (f fixture) call(t *testing.T, want int, dst any, args ...string) []byte {
	t.Helper()
	if !slices.Contains(args, "--format") {
		args = append(args, "--format", "json")
	}
	var out, diag bytes.Buffer
	code := run(t.Context(), args, nil, &out, &diag, f.proc)
	if code != want {
		t.Fatalf("%v: exit %d want %d, %s\n%.1200s", args, code, want, diag.String(), out.String())
	}
	if dst != nil {
		if err := json.Unmarshal(out.Bytes(), dst); err != nil {
			t.Fatalf("%v %.500s", err, out.String())
		}
	}
	return out.Bytes()
}
func (f fixture) approve(t *testing.T) {
	t.Helper()
	dir, _ := store.Dir()
	db, err := store.Open(dir, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo, err := canonical(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	text := string(read(t, f.task))
	if err = db.Approve(t.Context(), repo, f.task, source.Hash(text), text, "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestE2E_T05_OutsideDiff(t *testing.T) {
	f := setup(t)
	f.approve(t)
	before := hashes(t, f.repo)
	var r domain.Report
	raw := f.call(t, 20, &r, f.args("review", "--request-id", "demo-review")...)
	if len(r.Criteria) != 2 || len(r.Obligations) != 4 || r.Criteria[1].Status != "not_verified" || r.Verdict != "inconclusive" || r.Complete || !r.Simulation || r.Evaluation || r.Execution != "replay" || r.Freshness != "current" || r.Usage.Calls != 7 || r.Estimate.Remaining != 21 || r.Coverage.Completed != 2 {
		t.Fatalf("%s", raw)
	}
	for _, ch := range r.Subjects[0].Changes {
		if ch.Path == "csv.go" {
			t.Fatal("exporter in diff")
		}
	}
	if len(r.Findings) != 1 || r.Findings[0].Location.Path != "csv.go" || r.Findings[0].Status != "unresolved" {
		t.Fatal(r.Findings)
	}
	if !slices.Contains(r.Checks, "csv-authorized") || len(r.Scenarios) != 2 {
		t.Fatal(r.Checks, r.Scenarios)
	}
	if hashes(t, f.repo) != before {
		t.Fatal("changed checkout")
	}
	if os.Getenv("TASKCHECK_DEMO") == "1" {
		fmt.Print(report.Markdown(r))
	}
}

func TestE2E_T47_PlanRevision(t *testing.T) {
	f := setup(t)
	f.approve(t)
	var p, next domain.Plan
	f.call(t, 0, &p, f.args("plan", "--request-id", "first")...)
	if p.Estimate.Calls != 3 || p.Estimate.Remaining != 21 || len(p.Assignments) != 2 {
		t.Fatal(p.Estimate)
	}
	var status struct {
		Jobs []domain.Job `json:"jobs"`
	}
	f.call(t, 0, &status, "status", "--request-id", "first")
	if len(status.Jobs) != 3 {
		t.Fatal(status)
	}
	f.call(t, 0, &next, "plan", "--revise", p.ID, "--patch", contacts+"patch.yaml", "--request-id", "revision")
	if next.ID == p.ID || next.Parent == nil || *next.Parent != p.ID || next.Revision != 2 || next.Edit == nil || next.Edit.Author == "" || next.Edit.Reason == "" || next.Estimate != p.Estimate || next.Budget != p.Budget || next.Criteria[1].Then == p.Criteria[1].Then || next.Criteria[1].Question == "" || len(next.Scenarios) != 2 {
		t.Fatal(next)
	}
	f.call(t, 2, nil, "review", "--plan", p.ID)
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	write(t, bad, bytes.ReplaceAll(read(t, contacts+"patch.yaml"), []byte("csv-viewer"), []byte("shell")))
	f.call(t, 2, nil, "plan", "--revise", next.ID, "--patch", bad)
	var r, again domain.Report
	f.call(t, 20, &r, "review", "--plan", next.ID)
	f.call(t, 20, &again, "review", "--plan", next.ID)
	if again.RunID != r.RunID || r.ID != next.ID || r.Usage.Calls != 7 || r.Criteria[1].Status != "needs_clarification" {
		t.Fatal(r)
	}
	f.call(t, 2, nil, "plan", "--revise", next.ID, "--patch", contacts+"patch.yaml")
}
func TestE2E_T58_RequirementsAuthority(t *testing.T) {
	f := setup(t)
	var p domain.Plan
	f.call(t, 0, &p, f.args("plan")...)
	if p.Sources[0].Authority != "candidate_unapproved" || !slices.ContainsFunc(p.Gaps, func(g domain.Gap) bool { return g.Code == "requirements_untrusted" }) {
		t.Fatal(p.Sources, p.Gaps)
	}
	f.approve(t)
	original := read(t, f.task)
	write(t, f.task, original[:bytes.LastIndex(original, []byte("Скрыть"))])
	f.call(t, 0, &p, f.args("plan")...)
	if p.Sources[0].Authority != "approved_revision" || p.Sources[0].Digest != source.Hash(string(original)) || len(p.Criteria) != 2 || !slices.Contains(p.Criteria[1].Surfaces, "http_csv") {
		t.Fatal(p)
	}
	if err := os.Remove(f.task); err != nil {
		t.Fatal(err)
	}
	f.call(t, 0, &p, f.args("plan")...)
	if len(p.Criteria) != 2 || p.Sources[0].Authority != "approved_revision" {
		t.Fatal(p.Sources)
	}

	write(t, f.policy, bytes.ReplaceAll(read(t, f.policy), []byte("csv-authorized"), []byte("other-check")))
	f.call(t, 2, nil, "review", "--plan", p.ID)
}
func TestE2E_T11_StableReport(t *testing.T) {
	f := setup(t)
	f.approve(t)
	var r domain.Report
	args := f.args("review", "--request-id", "one")
	raw := f.call(t, 20, &r, args...)
	dir, _ := store.Dir()
	path := filepath.Join(dir, "runs", r.RunID)
	saved := read(t, filepath.Join(path, "report.json"))
	if !bytes.Equal(saved, raw) || !bytes.Equal(raw, f.call(t, 0, nil, "report", r.RunID)) || !bytes.Equal(raw, f.call(t, 20, nil, args...)) {
		t.Fatal("replay differs")
	}
	slices.Reverse(r.Jobs)
	slices.Reverse(r.Findings)
	slices.Reverse(r.Gaps)
	rebuilt, err := report.JSON(r)
	if err != nil || !bytes.Equal(rebuilt, bytes.TrimSpace(raw)) {
		t.Fatalf("unstable JSON %v", err)
	}
	md := f.call(t, 0, nil, "report", r.RunID, "--format", "md")
	if string(md) != report.Markdown(r) || !bytes.Equal(md, read(t, filepath.Join(path, "report.md"))) {
		t.Fatal("unstable Markdown")
	}
	host := f.call(t, 0, nil, "report", r.RunID, "--format", "host-summary")
	if bytes.Contains(host, []byte("csv.go")) || bytes.Contains(host, []byte("viewer")) || !bytes.Contains(host, []byte("taskcheck report "+r.RunID)) {
		t.Fatal(string(host))
	}
	altered := slices.Clone(args)
	altered[slices.Index(altered, "candidate")] = "fixed"
	f.call(t, 2, nil, altered...)
}

type changedInput struct {
	runner.Process
	captures int
	change   func()
	move     bool
}

func (p *changedInput) Run(ctx context.Context, dir, name string, in []byte, args ...string) ([]byte, error) {
	if slices.Contains(args, "--show-prefix") {
		p.captures++
		if p.captures == 2 && p.change != nil {
			p.change()
		}
	}
	if p.move && p.captures >= 2 {
		args = slices.Clone(args)
		for i, arg := range args {
			args[i] = strings.ReplaceAll(arg, "candidate^{commit}", "fixed^{commit}")
		}
	}
	return p.Process.Run(ctx, dir, name, in, args...)
}
func TestE2E_T31_StaleInputs(t *testing.T) {
	for _, what := range []string{"branch", "target", "policy"} {
		t.Run(what, func(t *testing.T) {
			f := setup(t)
			proc := &changedInput{Process: f.proc, move: what == "branch"}
			f.proc = proc
			if what == "target" {
				proc.change = func() { write(t, f.task, []byte("изменено")) }
			}
			if what == "policy" {
				proc.change = func() {
					if err := os.Remove(f.policy); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := hashes(t, f.repo)
			var r domain.Report
			f.call(t, 20, &r, f.args("review")...)
			if !r.Stale || r.Freshness != "changed" || before != hashes(t, f.repo) || len(r.Criteria) != 2 {
				t.Fatal(r.Freshness, proc.captures)
			}
		})
	}
}
func TestE2E_T08_MissingRequirements(t *testing.T) {
	f := setup(t)
	answers := []byte(`{"planner":[{"schema_version":1,"assignments":[{"question_id":"Q-senior-developer","role_id":"senior-developer","profile_id":"solo","risk":"low","fact":"Изменённых путей: 2","reason":"Оценка изменений карточки"}],"scenarios":[]}],"senior-developer":[{"schema_version":1,"candidates":[],"limitations":[]}]}`)
	write(t, f.answers, answers)
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	write(t, cfg, bytes.ReplaceAll(read(t, contacts+"config.yaml"), []byte("policy_id: contacts"), nil))
	var r domain.Report
	f.call(t, 21, &r, "review", "--demo", f.answers, "--diff-only", "--repo", f.repo, "--base", "base", "--head", "candidate", "--config", cfg)
	if r.Verdict != "reviewed_only" || r.ReviewType != "code_review" || r.Usage.Calls != 2 || !strings.Contains(report.Markdown(r), "Соответствие задаче не оценивалось") {
		t.Fatal(r)
	}
}

func TestContractActiveReplay(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	opts, err := parse([]string{"review", "--plan", "P", "--request-id", "K", "--format", "json"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s, err := openSession(opts, nil, &out, &spy{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	a := store.Action{ID: "R", Request: "K", Project: "demo", Command: "review", Digest: "inputs", Plan: "P", Budget: "B", Limit: 3}
	if _, _, err = s.db.Reserve(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if code, err := s.show(t.Context(), "R", "", true); err != nil || code != 22 || !strings.Contains(out.String(), "in_progress") {
		t.Fatal(code, err, out.String())
	}
	f := fixture{proc: &spy{}}
	var status store.State
	f.call(t, 0, &status, "status", "--request-id", "K")
	if status.State != "preparing" || status.ID != "R" {
		t.Fatal(status)
	}
	for range 2 {
		f.call(t, 0, &status, "cancel", "R")
		if !status.Cancelled {
			t.Fatal(status)
		}
	}
}

func TestContractStoredFailures(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CI", "1")
	f := fixture{proc: &spy{}}
	for _, args := range [][]string{{"status", "missing"}, {"cancel", "missing"}, {"plan", "--revise", "missing", "--patch", "none"}, {"review", "--plan", "missing"}, {"requirements", "approve", "--task", "none", "--non-interactive"}, {"review", "--demo", "none", "--roles", "qa-engineer", "--only-roles", "security-engineer", "--task", "-"}} {
		raw := f.call(t, 2, nil, args...)
		if !json.Valid(raw) {
			t.Fatal(string(raw))
		}
	}
}

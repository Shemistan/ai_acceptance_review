package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/internal/source/ci"
)

var (
	baseCommit  = strings.Repeat("a", 40)
	cardCommit  = strings.Repeat("b", 40)
	csvCommit   = strings.Repeat("c", 40)
	trialCommit = strings.Repeat("d", 40)
)

type sourceDouble struct {
	t                                       *testing.T
	remotes                                 map[string]string
	requests, git                           []string
	missing, move, substitute, fieldMissing bool
}

func (s *sourceDouble) RoundTrip(r *http.Request) (*http.Response, error) {
	s.requests = append(s.requests, r.URL.String())
	if r.Method != "GET" || r.Body != nil || r.URL.Scheme != "https" {
		s.t.Fatal("unexpected outbound data")
	}
	var raw string
	switch r.URL.Host + r.URL.Path {
	case "jira.invalid/rest/api/3/issue/ABC-1":
		if r.URL.Query().Get("fields") != "description,updated" {
			s.t.Fatal(r.URL)
		}
		raw = `{"key":"ABC-1","fields":{"description":"Approved card requirement","updated":"v1"}}`
		if s.fieldMissing {
			raw = `{"key":"ABC-1","fields":{"updated":"v1"}}`
		}
	case "api.github.com/repos/owner/contacts/pulls/1", "api.github.com/repos/owner/exports/pulls/248":
		id, n, head := "contacts", 1, cardCommit
		if strings.Contains(r.URL.Path, "exports") {
			if s.missing {
				return nil, errors.New("unavailable")
			}
			id, n, head = "exports", 248, csvCommit
		}
		if s.move && len(s.requests) > 1 {
			head = trialCommit
		}
		url := s.remotes[id+"-github"]
		if s.substitute {
			url = "https://github.com/other/untrusted.git"
		}
		raw = fmt.Sprintf(`{"number":%d,"base":{"sha":%q,"repo":{"clone_url":%q}},"head":{"sha":%q},"body":"PR context only"}`, n, baseCommit, url, head)
	default:
		s.t.Fatal(r.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
}
func (s *sourceDouble) Run(_ context.Context, dir, name string, in []byte, args ...string) ([]byte, error) {
	for len(args) > 1 && args[0] == "-c" {
		args = args[2:]
	}
	if name != "git" || len(args) == 0 {
		s.t.Fatal(name, args)
	}
	s.git = append(s.git, strings.Join(args, " "))
	id := filepath.Base(dir)
	data := "package " + id + "\n"
	oid := strings.Repeat("1", 40)
	if id == "exports" {
		oid = strings.Repeat("2", 40)
	}
	last := args[len(args)-1]
	switch args[0] {
	case "remote":
		return []byte(s.remotes[id+"-github"] + "\n"), nil
	case "rev-parse":
		ref := strings.TrimSuffix(last, "^{commit}")
		if ref == "--show-prefix" {
			return nil, nil
		}
		if ref == "origin/main" {
			ref = baseCommit
		}
		if ref == "feature/card" {
			ref = cardCommit
		}
		if slices.Contains([]string{baseCommit, cardCommit, csvCommit}, ref) {
			return []byte(ref), nil
		}
	case "merge-base":
		return []byte(baseCommit), nil
	case "ls-files":
		return nil, nil
	case "ls-tree":
		if last == baseCommit || last == "HEAD" {
			return nil, nil
		}
		return fmt.Appendf(nil, "100644 blob %s\tmain.go\x00", oid), nil
	case "cat-file":
		if string(in) != oid+"\n" {
			s.t.Fatal(string(in))
		}
		if last == "--batch-check=%(objectsize)" {
			return fmt.Appendf(nil, "%d\n", len(data)), nil
		}
		if last == "--batch" {
			return fmt.Appendf(nil, "%s blob %d\n%s\n", oid, len(data), data), nil
		}
	}
	s.t.Fatalf("unexpected Git operation %v", args)
	return nil, errors.New("unexpected Git operation")
}

func sourceFixture(t *testing.T) (fixture, *sourceDouble, config.Config, string) {
	f, _, _ := modelFixture(t)
	c := testSettings(t)
	c.PolicyID = ""
	c.Privacy.Network, c.Privacy.Models = "allowlist", "local_only"
	c.Privacy.RemoteSources = []string{"tracker", "contacts-github", "exports-github"}
	c.Sources.Jira.ID, c.Sources.Jira.Origin = "tracker", "https://jira.invalid"
	root := f.repo
	c.Sources.Roots = []string{filepath.Join(root, "services")}
	c.Sources.Remotes = map[string]string{}
	for _, id := range []string{"contacts", "exports"} {
		if err := os.MkdirAll(filepath.Join(root, "services", id), 0700); err != nil {
			t.Fatal(err)
		}
		c.Sources.Remotes[id+"-github"] = "https://github.com/owner/" + id + ".git"
	}
	f.repo = filepath.Join(root, "services", "contacts")
	tr := &sourceDouble{t: t, remotes: c.Sources.Remotes}
	f.proc = tr
	bundle := filepath.Join(root, "bundle.yaml")
	write(t, bundle, read(t, "../../testdata/m4/bundle.yaml"))
	saveConfig(t, c)
	return f, tr, c, bundle
}
func TestT25_SourceFailure(t *testing.T) {
	for _, kind := range []string{"changed", "substitution", "field"} {
		t.Run(kind, func(t *testing.T) {
			f, tr, _, _ := sourceFixture(t)
			tr.move, tr.substitute, tr.fieldMissing = kind == "changed", kind == "substitution", kind == "field"
			m := &localModel{}
			err := dispatchTest(t, f, m, tr, 3, nil, "review", "--repo", f.repo, "--jira", "ABC-1", "--pr", "1")
			want := "pr"
			if kind == "field" {
				want = "jira"
			}
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), want) || len(m.calls) > 0 || len(tr.requests) == 0 {
				t.Fatal(err, tr.requests)
			}
		})
	}
}

func TestT66_PrivacyDispatcher(t *testing.T) {
	f, tr, c, _ := sourceFixture(t)
	m := &localModel{}
	args := []string{"review", "--repo", f.repo, "--jira", "ABC-1", "--pr", "1"}
	var r domain.Report
	dispatchTest(t, f, m, tr, 20, &r, args...)
	if len(m.calls) == 0 || m.calls[0].Purpose != "extract" || !bytes.Contains(m.calls[0].Data, []byte("Approved card requirement")) || bytes.Contains(m.calls[0].Data, []byte("PR context only")) {
		t.Fatal("blind extraction")
	}
	if !slices.Contains(tr.requests, "https://jira.invalid/rest/api/3/issue/ABC-1?fields=description%2Cupdated") || !slices.Contains(tr.requests, "https://api.github.com/repos/owner/contacts/pulls/1") {
		t.Fatal(tr.requests)
	}
	before := len(tr.requests)
	o, err := parse([]string{"report", r.RunID, "--format", "json"})
	if err != nil {
		t.Fatal(err)
	}
	o.transport = tr
	if code, err := execute(t.Context(), o, nil, io.Discard, f.proc); code != 0 || err != nil || len(tr.requests) != before {
		t.Fatal(code, err, tr.requests)
	}
	c.Privacy.Network = "offline"
	saveConfig(t, c)
	tr.requests, tr.git = nil, nil
	dispatchTest(t, f, m, tr, 3, nil, args...)
	f.proc = &modelProcess{head: cardCommit}
	dispatchTest(t, f, m, tr, 3, nil, "review", "--repo", f.repo, "--scope", "worktree", "--jira", "ABC-1")
	if len(tr.requests) != 0 || slices.ContainsFunc(tr.git, func(s string) bool { return strings.HasPrefix(s, "fetch") }) {
		t.Fatal(tr.requests, tr.git)
	}
}

func bundleReview(t *testing.T, kind string, want int) domain.Report {
	t.Helper()
	f, tr, c, bundle := sourceFixture(t)
	tr.missing = kind == "missing"
	f.task = filepath.Join(config.Dir(), "bundle-task.md")
	raw := "Card\nCSV"
	write(t, f.task, []byte(raw))
	approved := criteria.Approved{Version: 1, At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Author: "owner", Sources: map[string]string{"T1": source.Hash(raw)}}
	for i, id := range []string{"contacts", "exports"} {
		text := strings.Split(raw, "\n")[i]
		quote := domain.Quote{ID: "T1", Start: i * 5, End: i*5 + len(text), StartLine: i + 1, EndLine: i + 1, Text: text}
		subjects := []string{id}
		if kind == "cross" && i == 1 {
			subjects = []string{"contacts", "exports"}
		}
		criterion := domain.Criterion{ID: fmt.Sprintf("AC-%02d", i+1), Subjects: subjects, Source: quote, Preconditions: []domain.Quote{}, Given: "viewer", When: "read", Then: text, Surfaces: []string{"http_json"}, Evidence: []string{"behavior"}, Mandatory: true, EffectType: "absence"}
		approved.Criteria = append(approved.Criteria, criterion)
		approved.Fragments = append(approved.Fragments, domain.Fragment{Source: quote, Decision: "mapped", Criterion: criterion.ID, Reason: "explicit"})
	}
	rawCriteria := encodeTest(t, approved)
	file := filepath.Join(config.Dir(), "criteria.json")
	write(t, file, rawCriteria)
	c.Sources.CriteriaDigest = source.Hash(string(rawCriteria))
	c.Sources.CIRegistry = filepath.Join(config.Dir(), "ci.json")
	saveConfig(t, c)
	args := []string{"--bundle", bundle, "--task", f.task, "--criteria", file}
	m := &localModel{}
	var p domain.Plan
	dispatchTest(t, f, m, tr, 0, &p, append([]string{"plan", "--explain"}, args...)...)
	if len(p.Subjects) != 2 || len(p.Obligations) < 2 || len(m.calls) != 1 || m.calls[0].Purpose != "plan" {
		t.Fatal(p.Subjects, p.Obligations, len(m.calls))
	}
	pol, err := policy.Load(t.Context(), c.PolicyID)
	if err != nil {
		t.Fatal(err)
	}
	settings := domain.Digest([]any{testSettings(t), pol})
	var records app.Attestations
	for _, sub := range p.Subjects {
		if sub.ID == "" {
			continue
		}
		id := sub.Subject
		name := "Test" + id
		outcome := ""
		if id == "exports" {
			outcome = "<failure>leak</failure>"
		}
		artifact := fmt.Sprintf(`<testsuite><testcase classname="app" name="%s">%s</testcase></testsuite>`, name, outcome)
		artifactPath := filepath.Join(config.Dir(), id+".xml")
		write(t, artifactPath, []byte(artifact))
		b := ci.Build{Binding: ci.Binding{SourceID: "trusted", BuildID: id, SubjectID: id, BaseSHA: sub.BaseSHA, HeadSHA: sub.HeadSHA, TestedRevision: sub.HeadSHA, SnapshotID: p.Snapshot, SettingsDigest: settings}, Digest: source.Hash(artifact), Format: "junit"}
		if kind == "trial" && id == "exports" {
			b.TestedRevision = trialCommit
		}
		for _, o := range p.Obligations {
			if o.Subject == id {
				b.Tests = []ci.Test{{Package: "app", Name: name, AssertionID: o.ID}}
				break
			}
		}
		record := app.Attestation{Build: b}
		if kind == "cross" && id == "exports" {
			record.Revisions = map[string]string{"contacts": trialCommit, "exports": csvCommit}
		}
		records = append(records, record)
		args = append(args, "--ci", artifactPath)
	}
	write(t, c.Sources.CIRegistry, encodeTest(t, records))
	var r domain.Report
	dispatchTest(t, f, m, tr, want, &r, append([]string{"review"}, args...)...)
	if len(r.Subjects) != 2 || r.Criteria[0].Status != "passed" || kind != "cross" && r.Subjects[0].Status != "passed" || r.Subjects[0].HeadSHA != cardCommit {
		t.Fatalf("%+v %+v %+v", r.Subjects, r.Observations, r.Gaps)
	}
	return r
}
func TestT38_MissingExport(t *testing.T) {
	r := bundleReview(t, "missing", 20)
	if r.Subjects[1].Status != "incomplete" || r.Criteria[1].Status != "not_verified" || len(r.Findings) != 0 {
		t.Fatal(r.Subjects, r.Criteria, r.Findings)
	}
}
func TestT46_TrialRevision(t *testing.T) {
	r := bundleReview(t, "trial", 20)
	if len(r.Observations) != 2 {
		t.Fatal(r.Gaps)
	}
	v := r.Observations[1]
	if v.Result != "invalid" || v.Verified || !bytes.Contains(v.Actual, []byte(trialCommit)) || !bytes.Contains(v.Actual, []byte(csvCommit)) {
		t.Fatal(v)
	}
}
func TestT54_ComponentEvidence(t *testing.T) {
	r := bundleReview(t, "complete", 10)
	if r.Subjects[1].Status != "failed" || r.Subjects[1].HeadSHA != csvCommit || r.Criteria[1].Status != "failed" || len(r.Observations) != 2 {
		t.Fatal(r.Subjects, r.Criteria)
	}
	for _, sub := range r.Subjects {
		if len(sub.Files) != 1 || sub.Files[0].Path != "main.go" {
			t.Fatal(sub.Files)
		}
	}
}
func TestT54_CrossServiceSHA(t *testing.T) {
	r := bundleReview(t, "cross", 20)
	if len(r.Observations) != 2 || r.Observations[1].Result != "invalid" || r.Observations[1].Verified {
		t.Fatal(r.Observations)
	}
}

func TestT25_SourceConflicts(t *testing.T) {
	for _, args := range [][]string{
		{"review", "--task", "a", "--pr", "1", "--base", "main"},
		{"review", "--task", "a", "--pr", "1", "--scope", "worktree"},
		{"review", "--task", "a", "--bundle", "b", "--repo", "r"},
		{"review", "--task", "a", "--bundle", "b", "--pr", "1"},
		{"review", "--task", "a", "--bundle", "b", "--head", "h"},
		{"review", "--criteria", "c", "--spec", "s"},
		{"review", "--diff-only", "--contract", "c"},
		{"review", "--diff-only", "--design", "d"},
		{"review", "--plan", "p", "--jira", "ABC-1"},
	} {
		if _, err := parse(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
func TestT54_APIContract(t *testing.T) {
	f, p, _ := modelFixture(t)
	path := filepath.Join(config.Dir(), "contract.yaml")
	data := []byte("openapi: 3.1.0\npaths:\n  /orders:\n    get:\n      responses:\n        '200': {description: ok}\n")
	write(t, path, data)
	args := []string{"plan", "--repo", f.repo, "--scope", "worktree", "--contract", path}
	var plan app.Preview
	f.call(t, 0, &plan, args...)
	if len(plan.Sources) != 1 || plan.Sources[0].Kind != "contract" || plan.Sources[0].Version != source.Hash(string(data)) || len(p.packets) != 0 {
		t.Fatal(plan.Sources)
	}
	write(t, path, []byte("openapi: 2.0\npaths: {}"))
	f.call(t, 2, nil, args...)
}

func TestT23_DesignManifest(t *testing.T) {
	f, _, _ := modelFixture(t)
	var web checks.Web
	web.Config.Viewport.Width, web.Config.Viewport.Height = 390, 844
	replayReferences(t, "ok")(&web, domain.Scenario{ID: "narrow"})
	file := filepath.Join(web.ReferenceRoot, "manifest.yaml")
	data := encodeTest(t, web.References["narrow-panel"])
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	fields["assertion_id"] = "narrow-panel"
	manifest := encodeTest(t, map[string]any{"version": 1, "references": []any{fields}})
	write(t, file, manifest)
	args := []string{"plan", "--repo", f.repo, "--scope", "worktree", "--design", file}
	var plan app.Preview
	f.call(t, 0, &plan, args...)
	if len(plan.Sources) != 1 || plan.Sources[0].Kind != "design" || len(plan.Gaps) == 0 {
		t.Fatal(plan)
	}
	doc := source.Document{ID: "T1", Authority: "approved_revision", Kind: "design", Text: string(manifest)}
	req := app.Request{Sources: []source.Document{doc}}
	binding := app.Binding{Refs: []string{file}}
	if err := loadDesign(t.Context(), &req, &binding); err != nil || len(req.Gaps) > 0 || binding.References["narrow-panel"].RequirementVersion != "1" {
		t.Fatal(err, req.Gaps)
	}
	fields["digest"] = strings.Repeat("0", 64)
	req.Sources[0].Text = string(encodeTest(t, map[string]any{"version": 1, "references": []any{fields}}))
	if err := loadDesign(t.Context(), &req, &binding); err != nil || len(req.Gaps) != 1 || req.Gaps[0].Code != "missing_reference" {
		t.Fatal(err, req.Gaps)
	}
	fields["path"] = "../other.png"
	write(t, file, encodeTest(t, map[string]any{"version": 1, "references": []any{fields}}))
	f.call(t, 2, nil, args...)
}

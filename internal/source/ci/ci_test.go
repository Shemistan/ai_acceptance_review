package ci

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/source"
)

type records struct {
	Build
	err   error
	calls int
}

func (s *records) Lookup(_ context.Context, sourceID, buildID string) (Build, error) {
	s.calls++
	if sourceID != "runner" || buildID != "job-9" {
		return Build{}, errors.New("unregistered build")
	}
	return s.Build, s.err
}

const start = `{"Package":"app","Test":"TestCSV","Action":"run"}` + "\n"
const pass = start + `{"Package":"app","Test":"TestCSV","Action":"pass","Elapsed":0.1}`
const suite = `<testsuites><testsuite><testcase classname="app" name="TestCSV">%s</testcase></testsuite></testsuites>`

func fixture(format, raw string) (*records, Binding, Test, Artifact) {
	want := Binding{SourceID: "runner", BuildID: "job-9", SnapshotID: "snapshot", SubjectID: "exports",
		BaseSHA: strings.Repeat("a", 40), HeadSHA: strings.Repeat("b", 40), TestedRevision: strings.Repeat("b", 40), SettingsDigest: source.Hash("settings")}
	test := Test{"app", "TestCSV", "AC-02.email"}
	reg := &records{Build: Build{Binding: want, Format: format, Digest: source.Hash(raw), Tests: []Test{test}}}
	return reg, want, test, Artifact{want.SourceID, want.BuildID, []byte(raw)}
}

func TestT46_TrialMerge(t *testing.T) {
	reg, want, test, file := fixture("go-test-json", pass)
	reg.BaseSHA = strings.Repeat("c", 40)
	reg.TestedRevision = strings.Repeat("d", 40)
	r, err := Import(t.Context(), reg, want, test, file)
	raw, _ := json.Marshal(r)
	if err == nil || r.Result != "invalid" || r.Expected != want || r.Actual != reg.Binding ||
		!strings.Contains(string(raw), want.HeadSHA) || !strings.Contains(string(raw), reg.TestedRevision) ||
		!strings.Contains(string(raw), reg.BaseSHA) || !strings.Contains(string(raw), want.BaseSHA) {
		t.Fatal(r, err)
	}
	// A separately selected merge may use this result for its own snapshot.
	reg.SnapshotID = "merge-snapshot"
	r, err = Import(t.Context(), reg, reg.Binding, test, file)
	if err != nil || r.Result != "satisfied" || r.Actual.HeadSHA == r.Actual.TestedRevision {
		t.Fatal(r, err)
	}
}

func TestT46_Provenance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*records, *Artifact)
	}{
		{"branch file", func(_ *records, f *Artifact) { f.SourceID = "workspace" }},
		{"other build", func(_ *records, f *Artifact) { f.BuildID = "job-10" }},
		{"forged metadata", func(r *records, _ *Artifact) { r.BuildID = "job-10" }},
		{"other source", func(r *records, _ *Artifact) { r.SourceID = "unknown" }},
		{"other snapshot", func(r *records, _ *Artifact) { r.SnapshotID = "other" }},
		{"other subject", func(r *records, _ *Artifact) { r.SubjectID = "contacts" }},
		{"other settings", func(r *records, _ *Artifact) { r.SettingsDigest = source.Hash("other") }},
		{"other assertion", func(r *records, _ *Artifact) { r.Tests[0].AssertionID = "AC-01" }},
		{"modified file", func(_ *records, f *Artifact) { f.Data = append(f.Data, ' ') }},
		{"unsupported", func(r *records, _ *Artifact) { r.Format = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, want, test, file := fixture("junit", strings.Replace(suite, "%s", "", 1))
			tc.change(reg, &file)
			r, err := Import(t.Context(), reg, want, test, file)
			if err == nil || r.Result != "invalid" || (file.SourceID != want.SourceID || file.BuildID != want.BuildID) && reg.calls != 0 {
				t.Fatal(r, err, reg.calls)
			}
		})
	}
	reg, want, test, file := fixture("go-test-json", pass)
	reg.err = errors.New("private diagnostic")
	r, err := Import(t.Context(), reg, want, test, file)
	if err == nil || strings.Contains(err.Error(), "private") || r.Result != "not_observed" || r.Reason != "environment_error" {
		t.Fatal(r, err)
	}
}

func TestT46_Formats(t *testing.T) {
	xml := func(body string) string { return strings.Replace(suite, "%s", body, 1) }
	for _, tc := range []struct{ name, format, raw, result string }{
		{"pass", "go-test-json", pass, "satisfied"},
		{"fail", "go-test-json", strings.Replace(pass, "pass", "fail", 1), "violated"},
		{"skip", "go-test-json", strings.Replace(pass, "pass", "skip", 1), "not_observed"},
		{"package only", "go-test-json", `{"Package":"app","Action":"pass"}`, "not_observed"},
		{"different test", "go-test-json", strings.ReplaceAll(pass, "TestCSV", "TestCard"), "not_observed"},
		{"duplicate", "go-test-json", pass + "\n" + pass, "invalid"},
		{"truncated", "go-test-json", pass + "\n{", "invalid"},
		{"missing run", "go-test-json", strings.TrimPrefix(pass, start), "invalid"},
		{"junit pass", "junit", xml("<system-out>redacted</system-out>"), "satisfied"},
		{"junit failure", "junit", xml("<failure>actual mismatch</failure>"), "violated"},
		{"junit skipped", "junit", xml("<skipped/>"), "not_observed"},
		{"junit error", "junit", xml("<error/>"), "not_observed"},
		{"junit empty", "junit", "<testsuite/>", "not_observed"},
		{"junit wrong package", "junit", strings.Replace(xml(""), "app", "another", 1), "not_observed"},
		{"junit duplicate", "junit", xml("") + xml(""), "invalid"},
		{"junit ambiguous", "junit", strings.Replace(xml(""), `name="TestCSV"`, `name="TestCard" name="TestCSV"`, 1), "invalid"},
		{"junit unknown", "junit", xml("<unknown/>"), "invalid"},
		{"junit directive", "junit", "<!DOCTYPE invalid>" + xml(""), "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, want, test, file := fixture(tc.format, tc.raw)
			r, err := Import(t.Context(), reg, want, test, file)
			if r.Result != tc.result || (err != nil) != (tc.result == "invalid") || r.Result != "satisfied" && r.Reason == "" {
				t.Fatal(r, err)
			}
		})
	}
}

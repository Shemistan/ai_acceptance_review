package config

import (
	"os"
	"strings"
	"testing"
)

func TestT01_StrictYAML(t *testing.T) {
	for _, fixture := range []string{"full", "solo", "codex"} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile("../../testdata/config/" + fixture + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			c, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			if fixture == "full" {
				if c.Orchestration.Mode != "hybrid" || len(c.Profiles) != 3 || c.Limits.MaxCalls != 24 {
					t.Fatal(c)
				}
			} else if c.Limits.MaxCalls != 12 || len(c.Profiles) != 1 || c.Privacy.RetentionDays != 14 || !c.Verdict.Mandatory || c.Checks.Generated || c.Checks.Mutations {
				t.Fatal(c)
			}
			if fixture == "codex" && c.Profiles["solo"].Adapter != "codex-cli" {
				t.Fatal(c)
			}
		})
	}
	data, err := os.ReadFile("../../testdata/config/solo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ old, new, field string }{
		{"parallel: 1\n  max_calls", "paralel: 1\n  max_calls", "paralel"},
		{"max_calls: 12", "max_calls: 1\n  max_calls: 2", "limits.max_calls"},
		{"reviewers: [solo]", "reviewers: [other]", "orchestration.reviewers"},
		{"orchestrator: solo", "orchestrator: missing", "orchestrator"},
		{"auditor: solo", "auditor: missing", "auditor"},
		{"max_calls: 12", "max_calls: -3", "max_calls"},
		{"max_calls: 12", "max_calls: \"1\"", "max_calls"},
		{"run_timeout: 20m", "run_timeout: 0s", "limits.run_timeout"},
		{"max_parallel: 1", "max_parallel: 0", "max_parallel"},
		{"reviewers: [solo]", "reviewers: []", "reviewers"},
		{"reviewers: [solo]", "reviewers: [solo, solo]", "reviewers"},
		{"version: 1", "version: 2", "version"},
		{"version: 1", "version: 1\nverdict: {require_all_mandatory: false}", "require_all_mandatory"},
		{"version: 1", "version: 1\n---\nversion: 1", "document"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			input := strings.Replace(string(data), tc.old, tc.new, 1)
			if _, err := Parse([]byte(input)); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Errorf("want path %s, got %v", tc.field, err)
			}
		})
	}
}

package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/domain"
)

func TestT76_ExplainRouting(t *testing.T) {
	f := setup(t)
	f.approve(t)
	md := string(f.call(t, 0, nil, f.args("plan", "--format", "md")...))
	for _, chain := range [][]string{
		{"AC-01", "Q-backend-developer", "backend-developer / solo", "viewer-card", "behavior"},
		{"AC-02", "Q-security-engineer", "security-engineer / solo", "viewer-export", "behavior"},
	} {
		found := false
		for line := range strings.SplitSeq(md, "\n") {
			parts := strings.Split(line, " → ")
			if len(parts) != len(chain) {
				continue
			}
			match := true
			for i, want := range chain {
				match = match && strings.Contains(parts[i], want)
			}
			if match {
				if strings.Contains(parts[3], "viewer-export") && strings.Contains(parts[3], "viewer-card") {
					t.Fatal(line)
				}
				found = true
			}
		}
		if !found {
			t.Fatal(chain, md)
		}
	}
	if _, err := parse([]string{"plan", "--task", "-", "--roles", "architect"}); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatal(err)
	}
}

func TestT77_NoPermittedReviewer(t *testing.T) {
	f := setup(t)
	f.approve(t)
	// The same profile may plan with metadata but may not receive source.
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	write(t, cfg, bytes.Replace(read(t, contacts+"config.yaml"), []byte("model: recorded"), []byte("model: recorded\n    data_classes: [task, metadata]"), 1))
	args := f.args("review", "--roles", "security-engineer")
	args[slices.Index(args, "--config")+1] = cfg
	var result domain.Report
	f.call(t, 20, &result, args...)
	if result.Usage.Calls != 3 || len(result.Assignments) != 0 {
		t.Fatal(result.Usage, result.Assignments)
	}
	for _, d := range result.Decisions {
		if d.Role == "security-engineer" && d.Decision == "missing" && d.Code == "unavailable" && slices.ContainsFunc(result.Gaps, func(g domain.Gap) bool { return g.ID == d.Gap && g.Required }) {
			return
		}
	}
	t.Fatal(result.Decisions)
}

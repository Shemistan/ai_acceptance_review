// Package findings groups hypotheses by cause and scope, never by line or title.
package findings

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/domain"
)

func New(c domain.Candidate, job string) domain.Finding {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	l := c.Location
	key := []string{l.Subject, path.Clean(l.Path), strings.TrimSpace(l.Symbol), norm(c.Condition), norm(c.Cause)}
	if job == "kernel" && l.Side == "evidence" {
		key[1] = ""
	}
	if norm(c.Cause) == "" || norm(c.Condition) == "" {
		key = append(key, c.Actual, c.Expected, strings.Join(domain.Sorted(c.Criteria), ","))
	}
	hash := domain.Digest(key)
	status := "advisory"
	if (c.Severity == "high" || c.Severity == "critical") && l.Path != "" && c.Actual != "" && c.Expected != "" {
		status = "unresolved"
	}
	return domain.Finding{Candidate: c, ID: "F-" + hash[:16], Fingerprint: hash, Origin: "unknown", Subjects: []string{l.Subject}, Status: status, Reviewers: []string{job}, Originals: []domain.Candidate{c}}
}
func Compare(a, b domain.Finding) int {
	level := func(f domain.Finding) int {
		return slices.Index([]string{"critical", "high", "medium", "low"}, f.Severity)
	}
	return cmp.Or(
		cmp.Compare(min(1, len(b.Basis)), min(1, len(a.Basis))),
		cmp.Compare(level(a), level(b)),
		slices.Compare(a.Criteria, b.Criteria),
		slices.Compare(a.Subjects, b.Subjects),
		cmp.Compare(a.Location.Path, b.Location.Path),
		cmp.Compare(a.ID, b.ID),
		slices.Compare(a.Reviewers, b.Reviewers),
	)
}
func Merge(in []domain.Finding) []domain.Finding {
	sorted := slices.Clone(in)
	slices.SortFunc(sorted, Compare)
	out := []domain.Finding{}
	index := map[string]int{}
	for _, f := range sorted {
		i, ok := index[f.Fingerprint]
		if !ok || f.Fingerprint == "" {
			index[f.Fingerprint] = len(out)
			out = append(out, f)
			continue
		}
		a := &out[i]
		union := func(x, y []string) []string { return domain.Sorted(append(slices.Clone(x), y...)) }
		a.Criteria = union(a.Criteria, f.Criteria)
		a.Reviewers = union(a.Reviewers, f.Reviewers)
		a.Evidence = union(a.Evidence, f.Evidence)
		a.Policies = union(a.Policies, f.Policies)
		a.Basis = union(a.Basis, f.Basis)
		a.Originals = append(slices.Clone(a.Originals), f.Originals...)
		if f.Status == "confirmed" || a.Status == "advisory" {
			a.Status = f.Status
		}
	}
	slices.SortFunc(out, Compare)
	return out
}

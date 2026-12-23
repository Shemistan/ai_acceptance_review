package snapshot

import (
	"errors"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/source/pr"
)

func (b Bundle) Subject(id string) (Subject, bool) {
	i, ok := slices.BinarySearchFunc(b.Subjects, id, func(s Subject, id string) int {
		return strings.Compare(s.ID, id)
	})
	if !ok {
		return Subject{}, false
	}
	return b.Subjects[i], true
}

// File never searches another subject when the path is missing or omitted.
func (b Bundle) File(subject, path string) (File, bool) {
	s, ok := b.Subject(subject)
	if !ok || s.Snapshot == nil {
		return File{}, false
	}
	i, ok := slices.BinarySearchFunc(s.Snapshot.Files, path, func(f File, path string) int {
		return strings.Compare(f.Path, path)
	})
	if !ok || s.Snapshot.Files[i].Omitted != "" {
		return File{}, false
	}
	f := s.Snapshot.Files[i]
	f.Data = slices.Clone(f.Data)
	return f, true
}

// CheckObservation checks only the version binding of a candidate result.
// Participants come from the scenario, independently of the observation.
// The caller must still verify the evidence and the comparison itself.
func (b Bundle) CheckObservation(snapshotID string, participants []string, tested map[string]string, result string) string {
	if b.ID == "" || snapshotID != b.ID || len(participants) == 0 || len(tested) != len(participants) ||
		!slices.Contains([]string{"satisfied", "violated", "not_observed"}, result) {
		return "invalid"
	}
	seen := map[string]bool{}
	for _, id := range participants {
		s, ok := b.Subject(id)
		if !ok || seen[id] || s.Snapshot == nil || tested[id] == "" || tested[id] != s.Snapshot.HeadSHA {
			return "invalid"
		}
		seen[id] = true
	}
	return result
}

// ScopeStatus summarizes the kernel's mandatory obligation statuses for
// this subject. Missing subjects cannot be credited or blamed for a result.
func (s Subject) ScopeStatus(statuses []string) string {
	switch {
	case !s.Required && len(statuses) == 0:
		return "context_only"
	case s.Snapshot == nil:
		return "incomplete"
	case slices.Contains(statuses, "failed"):
		return "failed"
	case len(statuses) == 0 || slices.ContainsFunc(statuses, func(v string) bool { return v != "passed" && v != "not_applicable" }):
		return "incomplete"
	default:
		return "passed"
	}
}

// Freshness compares a new capture to the original, retaining a known
// change even if the status of another component is unknown.
func (b Bundle) Freshness(now Bundle, err error) string {
	if errors.Is(err, ErrChanged) || errors.Is(err, pr.ErrChanged) {
		return "changed"
	}
	if err != nil || b.ID == "" || now.ID == "" {
		return "unknown"
	}
	if len(b.Subjects) != len(now.Subjects) {
		return "changed"
	}
	status := "current"
	for _, s := range b.Subjects {
		next, ok := now.Subject(s.ID)
		if !ok || s.Required != next.Required || s.PR != nil && next.PR != nil &&
			(s.PR.BaseSHA != next.PR.BaseSHA || s.PR.HeadSHA != next.PR.HeadSHA) {
			return "changed"
		}
		if s.Snapshot == nil || next.Snapshot == nil {
			if s.Required {
				status = "unknown"
			}
		} else if s.Digest != next.Digest {
			return "changed"
		}
	}
	return status
}

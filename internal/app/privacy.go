package app

import (
	"slices"

	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

// The original manifest identifies the input. Only this projection is used
// for model context, including derived facts from discovery and routing.
func modelSnapshot(s snapshot.Snapshot, exclude []string) snapshot.Snapshot {
	s.Files = slices.Clone(s.Files)
	hidden := func(name string) bool {
		return name != "" && (policy.Excluded(name, exclude) || policy.Sensitive(name))
	}
	s.Files = slices.DeleteFunc(s.Files, func(f snapshot.File) bool { return hidden(f.Path) })
	for i := range s.Files {
		f := &s.Files[i]
		if !f.Binary && policy.Sensitive(string(f.Data)) {
			f.Data = nil
			f.Omitted = "policy_denied"
		}
	}
	s.Changes = slices.DeleteFunc(slices.Clone(s.Changes), func(c snapshot.Change) bool { return hidden(c.Path) || hidden(c.OldPath) })
	s.Outside = slices.DeleteFunc(slices.Clone(s.Outside), hidden)
	return s
}

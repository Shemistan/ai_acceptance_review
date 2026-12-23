package roles

import (
	"errors"
	"slices"
	"strings"
)

type Selection struct {
	Competency       string
	Roles            []string
	RequiredExecutor string
}

var ErrUnsupported = errors.New("unsupported")

// Select takes a classified task or risk, never an arbitrary filename or
// repository signal. Executors are verified capabilities of the kernel.
// A successful selection supplies candidates only, never a passing observation.
func (c *Catalog) Select(topic string, executors []string) (Selection, error) {
	s := Selection{Competency: strings.ToLower(strings.TrimSpace(topic))}
	switch s.Competency {
	case "mobile", "native", "ios", "android", "mobile_client":
		s.Competency = "mobile"
		s.RequiredExecutor = "native"
	case "ci", "ci/cd", "pipeline":
		s.Competency = "ci"
	case "database_migration":
		s.Competency = "migration"
	case "docs":
		s.Competency = "documentation"
	}
	for _, id := range c.IDs() {
		r := c.roles[id]
		if slices.Contains(r.Competencies, s.Competency) && slices.Contains(r.Capabilities, "text") {
			s.Roles = append(s.Roles, id)
		}
	}
	if len(s.Roles) == 0 || (s.RequiredExecutor != "" && !slices.Contains(executors, s.RequiredExecutor)) {
		return s, ErrUnsupported
	}
	return s, nil
}

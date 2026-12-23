// Package roles builds a run-local catalog without modifying the M2 catalog.
package roles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/policy"
	builtin "github.com/Shemistan/taskcheck/roles"
	"github.com/Shemistan/taskcheck/roles/m3"
)

const MaxFileBytes = 64000

var checkID = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

type Role struct {
	builtin.Role
	Stage  string `json:"stage,omitempty"`
	Parent string `json:"extends,omitempty"`
	Hash   string `json:"template_sha256,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// Options is supplied by the owner. Approval and replacement values are
// SHA-256 hex digests of the exact file, keyed by role ID.
type Options struct {
	UserDir, Project              string
	ApprovedProject, Replacements map[string]string
	AllowedParents                []string            // nil permits any catalog role, empty denies all
	Checks                        map[string][]string // authorized check IDs by root role
	MaxTemporary                  *int                // nil defaults to two
}

// Catalog is owned by a single planning run. Finish adding specializations
// before handing it to parallel reviewers.
type Catalog struct {
	roles        map[string]Role
	parents      []string
	maxTemporary int
	temporary    []string
}

// Clone isolates proposals from rejected planning attempts.
func (c *Catalog) Clone() *Catalog {
	next := *c
	next.roles = maps.Clone(c.roles)
	next.temporary = slices.Clone(c.temporary)
	return &next
}

func (c *Catalog) IDs() []string { return slices.Sorted(maps.Keys(c.roles)) }

func (c *Catalog) Lookup(id string) (Role, bool) {
	r, ok := c.roles[id]
	r.Signals = slices.Clone(r.Signals)
	r.Competencies = slices.Clone(r.Competencies)
	r.Capabilities = slices.Clone(r.Capabilities)
	r.Checks = slices.Clone(r.Checks)
	return r, ok
}

func blank(s string) bool {
	return strings.TrimSpace(s) == "" || strings.IndexFunc(s, unicode.IsControl) >= 0
}

func parse(raw []byte) (Role, error) {
	var r Role
	if len(raw) > MaxFileBytes || !utf8.Valid(raw) || policy.Sensitive(string(raw)) {
		return r, errors.New("invalid role size, encoding or sensitive data")
	}
	r.Hash = fmt.Sprintf("%x", sha256.Sum256(raw))
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	data, start := bytes.CutPrefix(raw, []byte("---\n"))
	header, body, end := bytes.Cut(data, []byte("\n---\n"))
	if !start || !end || len(bytes.TrimSpace(body)) == 0 || bytes.IndexFunc(raw, func(ch rune) bool {
		return unicode.IsControl(ch) && ch != '\n' && ch != '\t'
	}) >= 0 {
		return Role{}, errors.New("invalid Markdown role")
	}
	if err := config.Decode(header, "role_file", &r); err != nil {
		return Role{}, fmt.Errorf("role header: %w", err)
	}
	switch r.ID {
	case "requirements-extractor", "requirements-auditor", "planner", "skeptic", "arbiter":
		return Role{}, errors.New("reserved role id")
	}
	if blank(r.Title) || slices.ContainsFunc(r.Signals, blank) || (r.Question != "" && blank(r.Question)) || (r.Evidence != "" && blank(r.Evidence)) {
		return Role{}, errors.New("invalid role metadata")
	}
	r.Instructions = strings.TrimSpace(string(body))
	return r, nil
}

func Load(ctx context.Context, opt Options) (*Catalog, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &Catalog{roles: map[string]Role{}, parents: slices.Clone(opt.AllowedParents), maxTemporary: 2}
	if opt.MaxTemporary != nil {
		if *opt.MaxTemporary < 0 {
			return nil, errors.New("negative temporary role limit")
		}
		c.maxTemporary = min(2, *opt.MaxTemporary)
	}
	for _, id := range slices.Sorted(maps.Keys(opt.Checks)) {
		checks := opt.Checks[id]
		seen := map[string]bool{}
		for _, check := range checks {
			if len(checks) > 128 || !checkID.MatchString(check) || seen[check] {
				return nil, fmt.Errorf("role %s: invalid authorized check_ids", id)
			}
			seen[check] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(builtin.Catalog)) {
		base, ok := builtin.Builtin[id]
		r := Role{Role: base, Stage: "M2"}
		if !ok {
			raw, err := m3.Files.ReadFile(id + ".md")
			if err != nil {
				return nil, err
			}
			r, err = parse(raw)
			if err != nil || r.ID != id || r.Stage != "M3" || r.Parent != "" {
				return nil, fmt.Errorf("invalid built-in role %s", id)
			}
		}
		r.Checks = append([]string{}, opt.Checks[id]...)
		c.roles[id] = r
	}
	files, err := readRoles(ctx, opt, c.roles)
	if err != nil {
		return nil, err
	}
	// Remove replaced definitions before walking the graph. A cycle cannot
	// terminate at a stale built-in version of the same ID.
	for id := range files {
		delete(c.roles, id)
	}
	visiting := map[string]bool{}
	var resolve func(string) error
	resolve = func(id string) error {
		if _, ok := c.roles[id]; ok {
			return nil
		}
		r, ok := files[id]
		if !ok {
			return fmt.Errorf("unknown parent %s", id)
		}
		if visiting[id] {
			return fmt.Errorf("role %s: inheritance cycle", id)
		}
		visiting[id] = true
		if r.Parent != "" {
			if err := resolve(r.Parent); err != nil {
				return err
			}
			if err := c.inherit(&r); err != nil {
				return err
			}
		} else if !subset(r.Checks, opt.Checks[id]) {
			return fmt.Errorf("role %s: forbidden check_ids", id)
		}
		c.roles[id] = r
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(files)) {
		if err := resolve(id); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func subset(requested, allowed []string) bool {
	for _, id := range requested {
		if !slices.Contains(allowed, id) {
			return false
		}
	}
	return true
}

func (c *Catalog) inherit(r *Role) error {
	p, ok := c.roles[r.Parent]
	if !ok || (c.parents != nil && !slices.Contains(c.parents, r.Parent)) {
		return fmt.Errorf("role %s: invalid or forbidden parent", r.ID)
	}
	if !subset(r.Checks, p.Checks) || !subset(r.Capabilities, p.Capabilities) ||
		!subset(r.Competencies, p.Competencies) || r.ContextBytes > p.ContextBytes {
		return fmt.Errorf("role %s: exceeds parent permissions", r.ID)
	}
	if r.Checks == nil {
		r.Checks = p.Checks
	}
	if r.Capabilities == nil {
		r.Capabilities = p.Capabilities
	}
	if r.Competencies == nil {
		r.Competencies = p.Competencies
	}
	if r.Signals == nil {
		r.Signals = p.Signals
	}
	if r.ContextBytes == 0 {
		r.ContextBytes = p.ContextBytes
	}
	if r.Question == "" {
		r.Question = p.Question
	}
	if r.Evidence == "" {
		r.Evidence = p.Evidence
	}
	return nil
}

var ErrLimit = errors.New("temporary role limit reached")

func sameAssignment(a, b Role) bool {
	// The schema requires unique IDs. Order in these sets has no effect
	// on the question or the permissions of the specialization.
	sameSet := func(x, y []string) bool { return len(x) == len(y) && subset(x, y) }
	return a.Parent == b.Parent && a.ContextBytes == b.ContextBytes &&
		a.Question == b.Question && a.Evidence == b.Evidence &&
		sameSet(a.Checks, b.Checks) && sameSet(a.Capabilities, b.Capabilities) &&
		sameSet(a.Competencies, b.Competencies) &&
		slices.Equal(strings.Fields(a.Instructions), strings.Fields(b.Instructions))
}

// Specialize returns the existing assignment for a renamed duplicate. On
// ErrLimit the planner must route the question to its parent or record a gap.
func (c *Catalog) Specialize(raw []byte, reason string) (Role, error) {
	r, err := parse(raw)
	if err != nil {
		return Role{}, err
	}
	if r.Parent == "" || r.Stage != "" || blank(reason) || len(reason) > 4096 || policy.Sensitive(reason) {
		return Role{}, errors.New("invalid temporary role or reason")
	}
	if err := c.inherit(&r); err != nil {
		return Role{}, err
	}
	if _, exists := c.roles[r.ID]; exists {
		return Role{}, fmt.Errorf("duplicate role %s", r.ID)
	}
	for _, id := range c.temporary {
		if sameAssignment(c.roles[id], r) {
			found, _ := c.Lookup(id)
			return found, nil
		}
	}
	if len(c.temporary) >= c.maxTemporary {
		return Role{}, ErrLimit
	}
	r.Reason = reason
	c.roles[r.ID] = r
	c.temporary = append(c.temporary, r.ID)
	result, _ := c.Lookup(r.ID)
	return result, nil
}

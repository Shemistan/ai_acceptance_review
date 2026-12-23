package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/source/pr"
)

// BundleReader holds owner-approved inputs. None of these grants come from
// the bundle file. Process must enforce local-only Git (as runner.Local does).
type BundleReader struct {
	Roots   []string
	Privacy config.Privacy
	PR      pr.Reader
	Process runner.Process
}

type bundleEntry struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Required bool   `json:"required"`
	Base     string `json:"base,omitempty"`
	Head     string `json:"head,omitempty"`
	RemoteID string `json:"remote_id,omitempty"`
	PR       int    `json:"pr,omitempty"`

	path, origin string
	unavailable  string
}

type Subject struct {
	ID       string       `json:"subject_id"`
	Digest   string       `json:"subject_digest"`
	Required bool         `json:"required"`
	Snapshot *Snapshot    `json:"snapshot,omitempty"`
	PR       *pr.Revision `json:"pull_request,omitempty"`
	Reason   string       `json:"reason,omitempty"`
}

type Bundle struct {
	ID       string    `json:"snapshot_id"`
	Subjects []Subject `json:"subjects"`
}

func bundleDigest(v any) string {
	// Only strings, integers, booleans and ordered lists enter this digest.
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func canonicalDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// Check the nearest existing ancestor as well, so an absent checkout can be
// reported as a gap without accepting an escape through a parent symlink.
func repoPath(dir, repo string, roots []string) (string, error) {
	if filepath.IsAbs(repo) || strings.IndexFunc(repo, unicode.IsControl) >= 0 {
		return "", errors.New("expected relative repo path")
	}
	path := filepath.Join(dir, repo)
	parent := path
	for {
		_, err := os.Lstat(parent)
		if !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return "", err
			}
			break
		}
		parent = filepath.Dir(parent)
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		if rel, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(rel) {
			if parent != path {
				return "", nil
			}
			return resolved, nil
		}
	}
	return "", errors.New("repo outside approved roots")
}

func validBundleRef(ref string) bool {
	return !strings.HasPrefix(ref, "-") && !strings.ContainsAny(ref, " ~^:?*[\\") &&
		!strings.Contains(ref, "..") && !strings.Contains(ref, "@{") && strings.IndexFunc(ref, unicode.IsControl) < 0
}

func (r BundleReader) prepare(ctx context.Context, file string) ([]bundleEntry, error) {
	raw, err := config.ReadFile(ctx, file)
	if err != nil {
		return nil, err
	}
	var m struct {
		Version  int           `json:"version"`
		Subjects []bundleEntry `json:"subjects"`
	}
	if err := config.Decode(raw, "bundle", &m); err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	if r.Process == nil || len(r.Roots) == 0 {
		return nil, errors.New("bundle: local process and approved roots required")
	}
	dir, err := canonicalDir(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, root := range r.Roots {
		if root == "" {
			return nil, errors.New("bundle: empty root")
		}
		path, err := canonicalDir(root)
		if err != nil {
			return nil, err
		}
		roots = append(roots, path)
	}
	slices.SortFunc(m.Subjects, func(a, b bundleEntry) int { return strings.Compare(a.ID, b.ID) })
	for i := range m.Subjects {
		e := &m.Subjects[i]
		if i > 0 && m.Subjects[i-1].ID == e.ID {
			return nil, fmt.Errorf("bundle: duplicate subject %s", e.ID)
		}
		if !validBundleRef(e.Base) || !validBundleRef(e.Head) {
			return nil, fmt.Errorf("bundle %s: invalid base/head", e.ID)
		}
		e.path, err = repoPath(dir, e.Repo, roots)
		if err != nil {
			return nil, fmt.Errorf("bundle %s: %w", e.ID, err)
		}
		if e.PR != 0 && r.PR.Remotes[e.RemoteID] == "" {
			return nil, fmt.Errorf("bundle %s: unregistered remote_id", e.ID)
		}
		if e.path == "" {
			e.unavailable = "repository unavailable"
			continue
		}
		if e.PR != 0 {
			g := git{r.Process, Options{Repo: e.path}}
			urls, err := g.run(ctx, nil, "remote", "get-url", "--all", "origin")
			if err != nil {
				e.unavailable = "origin unavailable"
				continue
			}
			e.origin = strings.TrimSuffix(string(urls), "\n")
			if strings.IndexFunc(e.origin, unicode.IsControl) >= 0 || e.origin != r.PR.Remotes[e.RemoteID] {
				return nil, fmt.Errorf("bundle %s: unapproved origin", e.ID)
			}
			if err := r.PR.CheckRemote(r.Privacy, pr.Ref{RemoteID: e.RemoteID, Number: e.PR}, e.origin); err != nil {
				e.unavailable = err.Error()
			}
		}
	}
	return m.Subjects, ctx.Err()
}

// Capture validates all entries before the first provider request. A missing
// component remains a named subject, never a substitute local branch.
func (r BundleReader) Capture(ctx context.Context, file string) (Bundle, error) {
	entries, err := r.prepare(ctx, file)
	if err != nil {
		return Bundle{}, err
	}
	var b Bundle
	var digests []string
	for _, e := range entries {
		s := Subject{ID: e.ID, Required: e.Required, Reason: e.unavailable}
		if s.Reason == "" {
			err := r.captureSubject(ctx, e, &s)
			if ctx.Err() != nil {
				return Bundle{}, ctx.Err()
			}
			if errors.Is(err, ErrChanged) || errors.Is(err, pr.ErrChanged) {
				return Bundle{}, fmt.Errorf("bundle %s: %w", e.ID, err)
			}
			if err != nil {
				s.Reason = err.Error()
			}
		}
		snapID := ""
		if s.Snapshot != nil {
			snapID = s.Snapshot.ID
		}
		// PR prose has its own document digest. Only the selected repository,
		// revision pair and Git manifest determine source identity.
		var base, head string
		if s.PR != nil {
			base, head = s.PR.BaseSHA, s.PR.HeadSHA
		}
		s.Digest = bundleDigest([]any{"subject-v1", e, e.origin, snapID, base, head})
		b.Subjects = append(b.Subjects, s)
		digests = append(digests, s.Digest)
	}
	b.ID = bundleDigest([]any{"bundle-v1", digests})
	return b, nil
}

func (r BundleReader) captureSubject(ctx context.Context, e bundleEntry, s *Subject) error {
	opt := Options{Repo: e.path, Scope: "branch", Base: e.Base, Head: e.Head, Exclude: r.Privacy.Exclude}
	if e.PR != 0 {
		rev, err := r.PR.Load(ctx, r.Privacy, pr.Ref{RemoteID: e.RemoteID, Number: e.PR}, e.origin)
		if err != nil {
			return err
		}
		s.PR = &rev
		opt.Base, opt.Head = rev.BaseSHA, rev.HeadSHA
	}
	// A provider call may have separated preflight and local capture.
	if path, err := canonicalDir(e.path); err != nil || path != e.path {
		return ErrChanged
	}
	snap, err := Capture(ctx, r.Process, opt)
	if errors.Is(err, ErrChanged) {
		return err
	}
	if err != nil {
		if s.PR != nil {
			return fmt.Errorf("%s: check local commits %s and %s and their history", s.PR.Ref, opt.Base, opt.Head)
		}
		return errors.New("snapshot unavailable: check local base, head and history")
	}
	if s.PR != nil {
		if snap.BaseSHA != opt.Base || snap.HeadSHA != opt.Head {
			return fmt.Errorf("%s: %w", s.PR.Ref, ErrChanged)
		}
		if err := r.PR.Verify(ctx, r.Privacy, *s.PR, e.origin); err != nil {
			return err
		}
	}
	s.Snapshot = &snap
	return nil
}

// PullRequest applies the bundle checks even for a single repository.
func (r BundleReader) PullRequest(ctx context.Context, repo string, number int) (Subject, error) {
	var s Subject
	raw, err := (git{r.Process, Options{Repo: repo}}).run(ctx, nil, "remote", "get-url", "--all", "origin")
	if err != nil {
		return s, fmt.Errorf("pr #%d: origin unavailable", number)
	}
	origin := strings.TrimSuffix(string(raw), "\n")
	var remote string
	for id, url := range r.PR.Remotes {
		if url == origin {
			if remote != "" {
				return s, errors.New("pr: ambiguous remote")
			}
			remote = id
		}
	}
	if remote == "" {
		return s, fmt.Errorf("pr #%d: unapproved origin", number)
	}
	s.ID, s.Required = "main", true
	err = r.captureSubject(ctx, bundleEntry{ID: s.ID, path: repo, origin: origin, PR: number, RemoteID: remote}, &s)
	return s, err
}

// Combined is only a discovery and review projection. Execution and
// provenance always use the original component manifests and revisions.
func (b Bundle) Combined() Snapshot {
	s := Snapshot{ID: b.ID, Scope: "bundle"}
	for _, sub := range b.Subjects {
		if sub.Snapshot == nil {
			continue
		}
		for _, f := range sub.Snapshot.Files {
			f.Path = sub.ID + "/" + f.Path
			s.Files = append(s.Files, f)
		}
		for _, ch := range sub.Snapshot.Changes {
			ch.Path = sub.ID + "/" + ch.Path
			if ch.OldPath != "" {
				ch.OldPath = sub.ID + "/" + ch.OldPath
			}
			s.Changes = append(s.Changes, ch)
		}
	}
	return s
}

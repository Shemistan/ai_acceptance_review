// Package pr pins a read-only pull request to an approved repository.
package pr

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/source"
)

type Ref struct {
	RemoteID string `json:"remote_id"`
	Number   int    `json:"pr"`
}

// Client resolves only registered IDs. Repository is the canonical clone URL
// of the base repository returned by the provider, not the author's fork.
type Client interface {
	PullRequest(context.Context, Ref) (Metadata, error)
}

type Metadata struct {
	Repository  string
	Number      int
	BaseSHA     string
	HeadSHA     string
	Description string
}

type Reader struct {
	Remotes map[string]string
	Client  Client
}

type Revision struct {
	Ref
	BaseSHA string          `json:"base_sha"`
	HeadSHA string          `json:"head_sha"`
	Context source.Document `json:"description"`
}

var ErrChanged = errors.New("source_changed")
var oid = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

func (ref Ref) String() string { return fmt.Sprintf("pr:%s#%d", ref.RemoteID, ref.Number) }

// CheckRemote is local so a bundle can validate every entry before any I/O
// against a provider. Never use a repository-supplied URL as a destination.
func (r Reader) CheckRemote(p config.Privacy, ref Ref, origin string) error {
	if p.Network != "allowlist" || !slices.Contains(p.RemoteSources, ref.RemoteID) {
		return fmt.Errorf("%s: remote read denied", ref)
	}
	if ref.Number <= 0 || ref.RemoteID == "" || origin == "" || r.Remotes[ref.RemoteID] != origin {
		return fmt.Errorf("%s: unapproved repository", ref)
	}
	return nil
}

func (r Reader) Load(ctx context.Context, p config.Privacy, ref Ref, origin string) (Revision, error) {
	if err := r.CheckRemote(p, ref, origin); err != nil {
		return Revision{}, err
	}
	if err := ctx.Err(); err != nil {
		return Revision{}, err
	}
	if r.Client == nil {
		return Revision{}, fmt.Errorf("%s: unsupported PR client", ref)
	}
	m, err := r.Client.PullRequest(ctx, ref)
	if err != nil {
		if ctx.Err() != nil {
			return Revision{}, ctx.Err()
		}
		return Revision{}, fmt.Errorf("%s: metadata unavailable", ref)
	}
	if m.Repository != origin || m.Number != ref.Number || !oid.MatchString(m.BaseSHA) ||
		!oid.MatchString(m.HeadSHA) || len(m.BaseSHA) != len(m.HeadSHA) {
		return Revision{}, fmt.Errorf("%s: invalid repository, number or revision", ref)
	}
	if len(m.Description) > config.MaxBytes || !utf8.ValidString(m.Description) || strings.ContainsRune(m.Description, 0) {
		return Revision{}, fmt.Errorf("%s: invalid description", ref)
	}
	doc := source.Document{ID: ref.String(), Purpose: "context", Authority: "unknown",
		Text: m.Description, Digest: source.Hash(m.Description)}
	return Revision{ref, m.BaseSHA, m.HeadSHA, doc}, nil
}

// Verify re-reads metadata after capture or before reporting. Never replace
// the pinned pair with a newer pair, even if the new commits exist locally.
func (r Reader) Verify(ctx context.Context, p config.Privacy, rev Revision, origin string) error {
	now, err := r.Load(ctx, p, rev.Ref, origin)
	if err != nil {
		return err
	}
	if now.HeadSHA != rev.HeadSHA || now.BaseSHA != rev.BaseSHA || now.Context.Digest != rev.Context.Digest {
		return fmt.Errorf("%s: %w", rev.Ref, ErrChanged)
	}
	return nil
}

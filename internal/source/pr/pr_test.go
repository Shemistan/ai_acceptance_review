package pr

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
)

type client struct {
	attempts []Ref
	response Metadata
}

func (c *client) PullRequest(_ context.Context, ref Ref) (Metadata, error) {
	c.attempts = append(c.attempts, ref)
	return c.response, nil
}

func TestT25_PinPR(t *testing.T) {
	const url = "https://git.invalid/repo.git"
	ref := Ref{"repo", 45}
	p := config.Privacy{Network: "allowlist", RemoteSources: []string{"repo"}}
	m := Metadata{url, 45, strings.Repeat("a", 40), strings.Repeat("b", 40), "context only"}
	c := &client{response: m}
	r := Reader{Remotes: map[string]string{"repo": url}, Client: c}
	rev, err := r.Load(t.Context(), p, ref, url)
	if err != nil || rev.Context.Purpose != "context" || rev.BaseSHA != m.BaseSHA || rev.HeadSHA != m.HeadSHA {
		t.Fatal(rev, err)
	}
	c.response.HeadSHA = strings.Repeat("c", 40)
	if err = r.Verify(t.Context(), p, rev, url); !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), ref.String()) ||
		rev.HeadSHA != m.HeadSHA || !slices.Equal(c.attempts, []Ref{ref, ref}) {
		t.Fatal(rev, err, c.attempts)
	}
	for _, change := range []func(*Metadata){
		func(m *Metadata) { m.Number++ }, func(m *Metadata) { m.Repository = "other" }, func(m *Metadata) { m.HeadSHA = "HEAD" },
	} {
		c.response = m
		change(&c.response)
		if _, err = r.Load(t.Context(), p, ref, url); err == nil || !strings.Contains(err.Error(), ref.String()) {
			t.Fatal(err)
		}
	}
}

func TestT66_PRNoNetwork(t *testing.T) {
	c := &client{}
	r := Reader{Remotes: map[string]string{"repo": "registered"}, Client: c}
	ref := Ref{"repo", 1}
	p := config.Privacy{Network: "offline", RemoteSources: []string{"repo"}}
	if _, err := r.Load(t.Context(), p, ref, "registered"); err == nil {
		t.Fatal("offline read")
	}
	p.Network = "allowlist"
	if _, err := r.Load(t.Context(), p, ref, "other"); err == nil {
		t.Fatal("unapproved origin")
	}
	p.RemoteSources = nil
	if _, err := r.Load(t.Context(), p, ref, "registered"); err == nil || len(c.attempts) != 0 {
		t.Fatal(err, c.attempts)
	}
}

package pr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// GitHub only accepts owner-registered HTTPS clone URLs. The RoundTripper
// handles authentication and never follows links in the response.
type GitHub struct {
	Remotes   map[string]string
	Transport http.RoundTripper
}

var githubRepo = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_-]+)/([A-Za-z0-9_][A-Za-z0-9_.-]*?)\.git$`)

func (g GitHub) PullRequest(ctx context.Context, ref Ref) (Metadata, error) {
	m := githubRepo.FindStringSubmatch(g.Remotes[ref.RemoteID])
	if m == nil || ref.Number < 1 || g.Transport == nil {
		return Metadata{}, errors.New("unsupported GitHub remote")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/%s/pulls/%d", m[1], m[2], ref.Number), nil)
	if err != nil {
		return Metadata{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := g.Transport.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return Metadata{}, errors.New("PR unavailable")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, config.MaxBytes+1))
	var v struct {
		Number int
		Body   string
		Base   struct {
			SHA  string
			Repo struct {
				URL string `json:"clone_url"`
			}
		}
		Head struct{ SHA string }
	}
	if err != nil || resp.StatusCode != 200 || len(raw) > config.MaxBytes || schemas.Decode(raw, new(map[string]json.RawMessage)) != nil || json.Unmarshal(raw, &v) != nil {
		return Metadata{}, errors.New("invalid PR response")
	}
	return Metadata{Repository: v.Base.Repo.URL, Number: v.Number, BaseSHA: v.Base.SHA, HeadSHA: v.Head.SHA, Description: v.Body}, nil
}

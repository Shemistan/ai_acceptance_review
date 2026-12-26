package external

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
)

// Binary or Endpoint must come from the owner's trusted settings. Use one
// adapter per destination. Invocation data never participates in routing.
type Adapter struct {
	Config    config.Config
	Project   string
	Binary    string
	Endpoint  string
	Executor  runner.Executor
	Transport http.RoundTripper
	dial      func(context.Context, string, string) (net.Conn, error)
}

type exchange func(context.Context, string, []byte, int) ([]byte, error)

func (a *Adapter) transport(ctx context.Context) (exchange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if (a.Binary == "") == (a.Endpoint == "") {
		return nil, providers.ErrIncompatible
	}
	if a.Endpoint != "" {
		return a.loopback()
	}
	if !filepath.IsAbs(a.Binary) || a.Project == "" || a.Executor == nil ||
		!runner.Outside(a.Project, filepath.Dir(a.Binary)) {
		return nil, providers.ErrIncompatible
	}
	path, err := runner.TrustedBinary(a.Project, a.Binary)
	if err != nil {
		return nil, providers.ErrIncompatible
	}
	sum, err := digest(path)
	if err != nil {
		return nil, providers.ErrIncompatible
	}
	send := func(ctx context.Context, method string, data []byte, limit int) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if now, err := digest(path); err != nil || now != sum {
			return nil, providers.ErrIncompatible
		}
		dir, err := os.MkdirTemp("", "taskcheck-external-*")
		if err != nil {
			return nil, errUnavailable
		}
		defer os.RemoveAll(dir)
		if !runner.Outside(a.Project, dir) {
			return nil, providers.ErrIncompatible
		}
		env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TASKCHECK_CHILD=1", "HOME=" + dir, "TMPDIR=" + dir}
		if os.Getenv("CLAUDECODE") != "" {
			env = append(env, "CLAUDECODE=1")
		}
		out, err := a.Executor.Execute(ctx, runner.Command{Path: path, Dir: dir, Args: []string{method}, Env: env, Input: data, Limit: limit})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errUnavailable
		}
		if len(out.Stdout) > limit || len(out.Stderr) > 64<<10 {
			return nil, providers.ErrInvalid
		}
		return out.Stdout, nil
	}
	help, err := send(ctx, "--help", nil, 64<<10)
	if err != nil {
		return nil, err
	}
	words := strings.FieldsFunc(string(help), func(r rune) bool { return strings.ContainsRune(" \t\n\r,|[]{}", r) })
	if !slices.Contains(words, "probe") || !slices.Contains(words, "run") {
		return nil, providers.ErrIncompatible
	}
	return send, nil
}

func digest(path string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	h.Sum(sum[:0])
	return sum, err
}

func (a *Adapter) loopback() (exchange, error) {
	u, err := url.Parse(a.Endpoint)
	if err != nil || a.Config.Privacy.Network != "allowlist" || u.Scheme != "http" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(a.Endpoint, "#") || u.RawPath != "" {
		return nil, providers.ErrIncompatible
	}
	addr, err := netip.ParseAddrPort(u.Host)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return nil, providers.ErrIncompatible
	}
	// No DNS, environment proxy, redirects, connection reuse or retries.
	tr := a.Transport
	if tr == nil {
		tr = &http.Transport{DialContext: a.dial, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10}
	}
	return func(ctx context.Context, method string, data []byte, limit int) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.JoinPath(method).String(), bytes.NewReader(data))
		if err != nil {
			return nil, providers.ErrIncompatible
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := tr.RoundTrip(req)
		if err != nil || resp == nil || resp.Body == nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errUnavailable
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errUnavailable
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || len(raw) > limit {
			return nil, providers.ErrInvalid
		}
		return raw, nil
	}, nil
}

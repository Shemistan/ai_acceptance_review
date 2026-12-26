// Package dockerapi speaks the Docker Engine HTTP API over a trusted Unix socket.
package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/sandbox"
)

var _ sandbox.Engine = (*Client)(nil)

type Client struct {
	http   *http.Client
	prefix string
	Arch   string
}

var ErrUnavailable = errors.New("unsupported: Docker socket unavailable")
var errNotFound = errors.New("Docker resource not found")
var errAlreadyStopped = errors.New("Docker container already stopped")

// New takes checks.engine.socket from trusted user configuration only.
func New(ctx context.Context, socket string) (*Client, error) {
	if socket == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		socket = filepath.Join(home, ".docker", "run", "docker.sock")
		if _, err := os.Stat(socket); errors.Is(err, os.ErrNotExist) {
			socket = "/var/run/docker.sock"
		}
	}
	if !filepath.IsAbs(socket) {
		return nil, errors.New("expected absolute Docker socket path")
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
			}
			return conn, nil
		},
		DisableCompression: true, IdleConnTimeout: 15 * time.Second,
	}
	return negotiate(ctx, tr)
}

func negotiate(ctx context.Context, tr http.RoundTripper) (*Client, error) {
	c := &Client{http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var v struct{ ApiVersion, Arch, Os string }
	if err := c.json(probe, "GET", "/version", nil, &v); err != nil {
		return nil, err
	}
	minor, err := strconv.Atoi(strings.TrimPrefix(v.ApiVersion, "1."))
	if err != nil || minor < 43 || v.ApiVersion != "1."+strconv.Itoa(minor) || v.Os != "linux" || (v.Arch != "arm64" && v.Arch != "amd64") {
		return nil, errors.New("unsupported: require Linux Docker Engine API 1.43+ on amd64 or arm64")
	}
	c.prefix = "/v" + v.ApiVersion
	c.Arch = v.Arch
	return c, nil
}

func (c *Client) request(ctx context.Context, method, path, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+c.prefix+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, errNotFound
	}
	if resp.StatusCode == http.StatusNotModified && strings.HasSuffix(req.URL.Path, "/stop") {
		return nil, errAlreadyStopped
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Docker %s %s: HTTP %d", method, strings.SplitN(path, "?", 2)[0], resp.StatusCode)
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("Docker response limit exceeded")
	}
	return data, nil
}

func (c *Client) json(ctx context.Context, method, path string, in, out any) error {
	var data []byte
	var err error
	if in != nil {
		data, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	raw, err := c.request(ctx, method, path, "application/json", data)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

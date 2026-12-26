package checks

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

//go:embed probe/wire.go probe/cmd/main.go
var sources embed.FS

type Builder interface {
	Build(context.Context, gobuild.Request) (gobuild.Binary, error)
}

// Probe can be reused for the lifetime of a runner on one architecture. Its
// source never comes from the project. Only the generated executable enters OCI.
type Probe struct {
	arch    string
	binary  []byte
	channel cipher.AEAD
}

func BuildProbe(ctx context.Context, arch string) (*Probe, error) {
	dir, err := os.MkdirTemp("", "taskcheck-probe-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err = os.Mkdir(filepath.Join(dir, "cmd"), 0700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	rand.Read(key)
	c, err := probe.Channel(key)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"wire.go", "cmd/main.go"} {
		data, err := sources.ReadFile("probe/" + name)
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return nil, err
		}
	}
	if err = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module github.com/Shemistan/taskcheck/internal/checks/probe\n\ngo 1.27.5\n"), 0600); err != nil {
		return nil, err
	}
	src := fmt.Sprintf("package main\nfunc init(){key=%#v}\n", key)
	if err = os.WriteFile(filepath.Join(dir, "cmd/key.go"), []byte(src), 0600); err != nil {
		return nil, err
	}
	b, err := (gobuild.Builder{}).Build(ctx, gobuild.Request{Snapshot: dir, Package: "./cmd", Arch: arch})
	if err != nil {
		return nil, err
	}
	return &Probe{arch, b.Data, c}, nil
}

type exchange func(context.Context, probe.Request) (probe.Response, error)

type stand struct {
	engine  sandbox.Engine
	spec    sandbox.ContainerSpec
	server  sandbox.Container
	request exchange
}

func (s *stand) close() error {
	var err error
	if s.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = s.server.Stop(ctx)
	}
	return errors.Join(err, sandbox.Cleanup(s.engine, s.spec.Labels))
}

func (s *stand) start(ctx context.Context, r Runner, args []string) error {
	p := r.Probe
	if p == nil || p.arch != r.Arch || p.channel == nil {
		return errors.New("probe architecture mismatch")
	}
	image, err := s.engine.BuildImageFromScratch(ctx, p.binary, s.spec.Labels)
	if err != nil {
		return err
	}
	network, err := s.engine.CreateNetwork(ctx, s.spec.Labels)
	if err != nil {
		return err
	}
	s.spec.NetworkMode, s.spec.NetworkID, s.spec.NetworkAlias = "internal", network, "service"
	s.spec.Args = args
	s.server, err = s.engine.Run(ctx, s.spec)
	if err != nil {
		return err
	}
	spec := sandbox.HardenedSpec(image, s.spec.Labels)
	spec.NetworkMode, spec.NetworkID = "internal", network
	spec.Timeout = 15 * time.Second
	s.request = func(ctx context.Context, q probe.Request) (probe.Response, error) {
		var resp probe.Response
		data, err := json.Marshal(q)
		if err != nil || len(data) > 80<<10 {
			return resp, errors.New("request exceeds probe limit")
		}
		arg := probe.Seal(p.channel, data, nil)
		spec := spec
		spec.Args = []string{arg}
		client, err := s.engine.Run(ctx, spec)
		if err != nil {
			return resp, err
		}
		code, err := client.Wait(ctx)
		if err != nil || code != 0 {
			return resp, errors.New("probe unavailable")
		}
		out, _, err := client.Logs(ctx)
		if err != nil {
			return resp, err
		}
		raw, err := probe.Open(p.channel, strings.TrimSpace(string(out)), []byte(arg))
		if err != nil || json.Unmarshal(raw, &resp) != nil || len(resp.Body) > probe.MaxBody || resp.Status < 100 || resp.Status > 599 {
			return probe.Response{}, errors.New("invalid probe response")
		}
		return resp, nil
	}
	return nil
}

// Replay supplies a test transport for the probe and the browser session.
// The engine must still be a double, and cannot issue production evidence.
func (r *Runner) Replay(channel cipher.AEAD, open func(context.Context, browser.Config) (Page, error)) {
	if !testing.Testing() {
		panic("replay requires go test")
	}
	r.Probe = &Probe{r.Arch, []byte("probe-double"), channel}
	r.openPage = open
}

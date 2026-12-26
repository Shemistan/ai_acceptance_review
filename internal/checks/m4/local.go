package m4

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Shemistan/taskcheck/internal/sandbox"
	"github.com/Shemistan/taskcheck/internal/sandbox/dockerapi"
)

// The scratch engine intentionally requires job-owned images without
// volumes. These two explicitly pinned, prebuilt images are read-only inputs,
// never labelled or reaped as job products.
type localEngine struct {
	*dockerapi.Client
	http               *http.Client
	postgres, external string
}

func NewLocalEngine(ctx context.Context, socket, postgresDigest, externalDigest string) (sandbox.Engine, error) {
	if postgresDigest != "" && !sandbox.ValidDigest(postgresDigest) || externalDigest != "" && !sandbox.ValidDigest(externalDigest) ||
		postgresDigest == externalDigest {
		return nil, errors.New("expected distinct immutable local image IDs")
	}
	e, err := connect(ctx, socket)
	if err != nil {
		return nil, err
	}
	e.postgres, e.external = postgresDigest, externalDigest
	return e, nil
}

func connect(ctx context.Context, socket string) (*localEngine, error) {
	if socket == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		socket = filepath.Join(home, ".docker", "run", "docker.sock")
		if _, err = os.Stat(socket); errors.Is(err, os.ErrNotExist) {
			socket = "/var/run/docker.sock"
		}
	}
	c, err := dockerapi.New(ctx, socket)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{DisableCompression: true, IdleConnTimeout: 15 * time.Second, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", socket)
	}}
	return &localEngine{Client: c, http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (e *localEngine) request(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return os.ErrNotExist
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("local image job: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return errors.New("invalid Docker response")
	}
	if data, ok := out.(*[]byte); ok {
		*data = raw
		return nil
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (e *localEngine) Run(ctx context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	if s.Image != e.postgres && s.Image != e.external {
		return e.Client.Run(ctx, s)
	}
	return sandbox.Launch(ctx, e, s, func(ctx context.Context) (sandbox.Container, error) {
		return e.start(ctx, s)
	})
}

func (e *localEngine) start(ctx context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	var img struct {
		ID     string
		Config struct{ Volumes map[string]any }
	}
	pg := s.Image == e.postgres
	ref := s.Image
	if pg {
		ref = "postgres:16"
	}
	if err := e.request(ctx, "GET", "/images/"+ref+"/json", nil, &img); err != nil {
		return nil, err
	}
	if img.ID != s.Image {
		return nil, errors.New("local image identity mismatch")
	}
	tmpfs := map[string]string{"/tmp": fmt.Sprintf("rw,noexec,nosuid,nodev,mode=1777,size=%d", s.TmpfsBytes)}
	network := "none"
	if pg {
		if s.NetworkMode != "internal" || len(s.Args) != 10 || s.Args[0] != "sh" || s.Args[1] != "-c" || s.Args[2] != pgScript {
			return nil, errors.New("invalid PostgreSQL job")
		}
		var netInfo struct {
			ID       string
			Internal bool
			Labels   map[string]string
		}
		if err := e.request(ctx, "GET", "/networks/"+s.NetworkID, nil, &netInfo); err != nil {
			return nil, err
		}
		if netInfo.ID != s.NetworkID || !netInfo.Internal || !maps.Equal(netInfo.Labels, s.Labels.Map()) {
			return nil, errors.New("foreign PostgreSQL network")
		}
		network = s.NetworkID
		for volume := range img.Config.Volumes {
			if volume != "/var/lib/postgresql/data" {
				return nil, errors.New("unexpected PostgreSQL volume")
			}
			// Shadow the declared volume. PGDATA lives in the bounded /tmp.
			tmpfs[volume] = "rw,noexec,nosuid,nodev,size=1048576"
		}
	} else if s.NetworkMode != "none" || len(img.Config.Volumes) != 0 || len(s.Args) != 1 {
		return nil, errors.New("unsafe external runner image")
	}
	host := map[string]any{
		"NetworkMode": network, "ReadonlyRootfs": s.ReadonlyRootfs, "CapDrop": s.CapDrop,
		"SecurityOpt": []string{"no-new-privileges:true"}, "PidsLimit": s.PidsLimit,
		"Memory": s.Memory, "MemorySwap": s.Memory, "NanoCpus": s.NanoCPUs, "Tmpfs": tmpfs,
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "1m", "max-file": "1"}},
	}
	body := map[string]any{"Image": s.Image, "User": s.User, "Cmd": s.Args, "Labels": s.Labels.Map(), "HostConfig": host}
	var created struct{ ID string }
	if err := e.request(ctx, "POST", "/containers/create", body, &created); err != nil {
		return nil, err
	}
	if !sandbox.ValidDigest("sha256:" + created.ID) {
		return nil, errors.New("invalid container ID")
	}
	c := &localContainer{e, "/containers/" + created.ID}
	return c, e.request(ctx, "POST", c.path+"/start", nil, nil)
}

type localContainer struct {
	engine *localEngine
	path   string
}

func (c *localContainer) Wait(ctx context.Context) (int, error) {
	var v struct {
		StatusCode *int
		Error      *struct{ Message string }
	}
	if err := c.engine.request(ctx, "POST", c.path+"/wait?condition=not-running", nil, &v); err != nil {
		return -1, err
	}
	if v.StatusCode == nil || v.Error != nil {
		return -1, errors.New("local job wait failed")
	}
	return *v.StatusCode, nil
}

func (c *localContainer) Stop(ctx context.Context) error {
	return c.engine.request(ctx, "POST", c.path+"/stop?t=1", nil, nil)
}

func (c *localContainer) Logs(ctx context.Context) ([]byte, []byte, error) {
	var data []byte
	if err := c.engine.request(ctx, "GET", c.path+"/logs?stdout=1&stderr=1", nil, &data); err != nil {
		return nil, nil, err
	}
	var streams [2]bytes.Buffer
	for len(data) > 0 {
		if len(data) < 8 || data[0] < 1 || data[0] > 2 || binary.BigEndian.Uint32(data[4:8]) > uint32(len(data)-8) {
			return nil, nil, errors.New("invalid Docker log frame")
		}
		end := 8 + int(binary.BigEndian.Uint32(data[4:8]))
		streams[data[0]-1].Write(data[8:end])
		data = data[end:]
	}
	return streams[0].Bytes(), streams[1].Bytes(), nil
}

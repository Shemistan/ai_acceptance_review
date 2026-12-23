package dockerapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/Shemistan/taskcheck/internal/sandbox"
)

func (c *Client) Run(ctx context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	return sandbox.Launch(ctx, c, s, func(ctx context.Context) (sandbox.Container, error) {
		return c.start(ctx, s)
	})
}

func (c *Client) start(ctx context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	var img struct {
		ID     string
		Config struct {
			Labels  map[string]string
			Volumes map[string]any
		}
	}
	if err := c.json(ctx, "GET", "/images/"+s.Image+"/json", nil, &img); err != nil {
		if errors.Is(err, errNotFound) {
			return nil, errors.New("unsupported: missing local job image")
		}
		return nil, err
	}
	if img.ID != s.Image || !owned(img.Config.Labels, s.Labels) || len(img.Config.Volumes) != 0 {
		return nil, errors.New("expected job image without volumes")
	}
	host := map[string]any{
		"NetworkMode": "none", "ReadonlyRootfs": s.ReadonlyRootfs, "CapDrop": s.CapDrop,
		"SecurityOpt": []string{"no-new-privileges:true"}, "PidsLimit": s.PidsLimit,
		"Memory": s.Memory, "MemorySwap": s.Memory, "NanoCpus": s.NanoCPUs,
		"Tmpfs":     map[string]string{"/tmp": fmt.Sprintf("rw,noexec,nosuid,nodev,mode=1777,size=%d", s.TmpfsBytes)},
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "8m", "max-file": "1"}},
	}
	body := map[string]any{"Image": s.Image, "User": s.User, "Cmd": s.Args, "Labels": s.Labels.Map(), "HostConfig": host}
	if s.NetworkMode == "internal" {
		var network resource
		if err := c.json(ctx, "GET", "/networks/"+s.NetworkID, nil, &network); err != nil {
			return nil, err
		}
		if network.ID != s.NetworkID || !network.Internal || !owned(network.Labels, s.Labels) {
			return nil, errors.New("expected internal network owned by this job")
		}
		host["NetworkMode"] = s.NetworkID
		if s.NetworkAlias != "" {
			body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{s.NetworkID: map[string]any{"Aliases": []string{s.NetworkAlias}}}}
		}
	}
	var r resource
	if err := c.json(ctx, "POST", "/containers/create", body, &r); err != nil {
		return nil, err
	}
	if !validID(r.ID) {
		return nil, errors.New("invalid Docker container ID")
	}
	p := &container{c, "/containers/" + r.ID}
	if err := c.json(ctx, "POST", p.path+"/start", nil, nil); err != nil {
		// The daemon may have started it even if the response was lost.
		return p, err
	}
	return p, nil
}

type container struct {
	client *Client
	path   string
}

func (p *container) Wait(ctx context.Context) (int, error) {
	var status struct {
		StatusCode *int
		Error      *struct{ Message string }
	}
	if err := p.client.json(ctx, "POST", p.path+"/wait?condition=not-running", nil, &status); err != nil {
		return -1, err
	}
	if status.Error != nil || status.StatusCode == nil {
		return -1, errors.New("Docker wait failed")
	}
	return *status.StatusCode, nil
}

func (p *container) Stop(ctx context.Context) error {
	err := p.client.json(ctx, "POST", p.path+"/stop?t=1", nil, nil)
	if errors.Is(err, errNotFound) || errors.Is(err, errAlreadyStopped) {
		return nil
	}
	return err
}

func (p *container) Logs(ctx context.Context) ([]byte, []byte, error) {
	data, err := p.client.request(ctx, "GET", p.path+"/logs?stdout=1&stderr=1", "", nil)
	if err != nil {
		return nil, nil, err
	}
	var stdout, stderr bytes.Buffer
	for len(data) > 0 {
		if len(data) < 8 || (data[0] != 1 && data[0] != 2) || binary.BigEndian.Uint32(data[4:8]) > uint32(len(data)-8) {
			return nil, nil, errors.New("invalid Docker log frame")
		}
		n := 8 + int(binary.BigEndian.Uint32(data[4:8]))
		if data[0] == 1 {
			stdout.Write(data[8:n])
		} else {
			stderr.Write(data[8:n])
		}
		data = data[n:]
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

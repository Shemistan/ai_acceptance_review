package dockerapi

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"

	"github.com/Shemistan/taskcheck/internal/sandbox"
)

func (c *Client) ImagePresent(ctx context.Context, id string) (bool, error) {
	if !sandbox.ValidDigest(id) {
		return false, errors.New("expected image digest")
	}
	var image struct{ ID string }
	err := c.json(ctx, "GET", "/images/"+id+"/json", nil, &image)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return image.ID == id, nil
}

const scratchDockerfile = "FROM scratch\nCOPY candidate /candidate\nENTRYPOINT [\"/candidate\"]\n"

// ScratchTemplate identifies the only approved build template. The resulting
// OCI image digest depends on the candidate and is recorded on each attempt.
func ScratchTemplate() string {
	return fmt.Sprintf("scratch@sha256:%x", sha256.Sum256([]byte(scratchDockerfile)))
}

// Never accept a Dockerfile, tar paths or build switches from a snapshot.
func (c *Client) BuildImageFromScratch(ctx context.Context, binary []byte, l sandbox.Labels) (string, error) {
	if err := l.Validate(); err != nil {
		return "", err
	}
	if len(binary) == 0 || len(binary) > 128<<20 {
		return "", errors.New("invalid binary size")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	files := []struct {
		name string
		data []byte
	}{
		{"Dockerfile", []byte(scratchDockerfile)},
		{"candidate", binary},
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0555, Size: int64(len(f.data))}); err != nil {
			return "", err
		}
		if _, err := tw.Write(f.data); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	labels, _ := json.Marshal(l.Map())
	query := url.Values{"labels": {string(labels)}, "networkmode": {"none"}, "pull": {"0"}, "rm": {"1"}, "forcerm": {"1"}}
	raw, err := c.request(ctx, "POST", "/build?"+query.Encode(), "application/x-tar", buf.Bytes())
	if err != nil {
		return "", err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var id string
	for {
		var msg struct {
			Error       string
			ErrorDetail json.RawMessage
			Aux         struct{ ID string }
		}
		err := dec.Decode(&msg)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if msg.Error != "" || msg.ErrorDetail != nil {
			return "", errors.New("Docker scratch build failed")
		}
		if msg.Aux.ID != "" {
			id = msg.Aux.ID
		}
	}
	if !sandbox.ValidDigest(id) {
		return "", errors.New("missing Docker build digest")
	}
	return id, nil
}

func (c *Client) CreateNetwork(ctx context.Context, l sandbox.Labels) (string, error) {
	if err := l.Validate(); err != nil {
		return "", err
	}
	body := map[string]any{"Name": "taskcheck-" + l.RunID + "-" + l.JobID, "Driver": "bridge", "Internal": true, "Labels": l.Map()}
	var n resource
	if err := c.json(ctx, "POST", "/networks/create", body, &n); err != nil {
		return "", err
	}
	if !validID(n.ID) {
		return "", errors.New("invalid Docker network ID")
	}
	return n.ID, nil
}

type resource struct {
	ID       string
	Labels   map[string]string
	Internal bool
}

func validID(id string) bool { return sandbox.ValidDigest("sha256:" + id) }

func owned(labels map[string]string, l sandbox.Labels) bool {
	for k, v := range l.Map() {
		if labels[k] != v {
			return false
		}
	}
	return true
}

// Verify all ownership labels locally as well as filtering at the daemon.
// Never prune globally or remove an unrelated parent image.
func (c *Client) list(ctx context.Context, kind string, l sandbox.Labels) ([]resource, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	var labels []string
	for k, v := range l.Map() {
		labels = append(labels, k+"="+v)
	}
	slices.Sort(labels)
	filters, _ := json.Marshal(map[string][]string{"label": labels})
	path := "/" + kind
	q := url.Values{"filters": {string(filters)}}
	if kind != "networks" {
		path += "/json"
		q.Set("all", "1")
	}
	var items []resource
	if err := c.json(ctx, "GET", path+"?"+q.Encode(), nil, &items); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(r resource) bool { return !owned(r.Labels, l) }), nil
}

func (c *Client) Reap(ctx context.Context, l sandbox.Labels) error {
	if err := l.Validate(); err != nil {
		return err
	}
	var errs []error
	for _, kind := range []string{"containers", "networks", "images"} {
		items, err := c.list(ctx, kind, l)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, item := range items {
			path := "/" + kind + "/" + item.ID
			if kind == "images" {
				if !sandbox.ValidDigest(item.ID) {
					return errors.New("invalid Docker image ID")
				}
				path += "?noprune=1"
			} else {
				if !validID(item.ID) {
					return fmt.Errorf("invalid Docker %s ID", kind)
				}
				if kind == "containers" {
					path += "?force=1&v=1"
				}
			}
			err := c.json(ctx, "DELETE", path, nil, nil)
			if err != nil && !errors.Is(err, errNotFound) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

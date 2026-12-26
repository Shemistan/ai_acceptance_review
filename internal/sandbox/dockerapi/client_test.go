package dockerapi

import (
	"archive/tar"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

var labels = sandbox.Labels{RunID: "run1", JobID: "job1", Created: time.Unix(100, 0)}
var imageID = "sha256:" + strings.Repeat("a", 64)
var networkID = strings.Repeat("b", 64)
var containerID = strings.Repeat("c", 64)

func TestT24_Version(t *testing.T) {
	for _, v := range []string{"1.42", "1.43", "1.51", "bogus"} {
		c, err := negotiate(t.Context(), transport(func(r *http.Request) *http.Response {
			if r.URL.Path != "/version" {
				t.Fatal(r.URL)
			}
			return reply(200, fmt.Sprintf(`{"ApiVersion":%q,"Arch":"amd64","Os":"linux"}`, v))
		}))
		if v == "1.43" || v == "1.51" {
			if err != nil || c.prefix != "/v"+v || c.Arch != "amd64" {
				t.Fatal(c, err)
			}
		} else if err == nil {
			t.Fatalf("accepted %s", v)
		}
	}
}

func TestT24_DockerProtocol(t *testing.T) {
	ctx := t.Context()
	encoded, _ := json.Marshal(labels.Map())
	c, err := negotiate(ctx, transport(func(r *http.Request) *http.Response {
		q := r.URL.Query()
		switch r.Method + " " + r.URL.Path {
		case "GET /version":
			return reply(200, `{"ApiVersion":"1.47","Os":"linux","Arch":"arm64"}`)
		case "POST /v1.47/build":
			if r.Header.Get("Content-Type") != "application/x-tar" || q.Get("pull") != "0" || q.Get("networkmode") != "none" || q.Get("labels") != string(encoded) {
				t.Fatal(q)
			}
			tr := tar.NewReader(r.Body)
			for _, file := range []struct{ name, body string }{
				{"Dockerfile", "FROM scratch\nCOPY candidate /candidate\nENTRYPOINT [\"/candidate\"]\n"},
				{"candidate", "binary"},
			} {
				h, err := tr.Next()
				if err != nil || h.Name != file.name || h.Mode != 0555 {
					t.Fatal(h, err)
				}
				data, err := io.ReadAll(tr)
				if err != nil || string(data) != file.body {
					t.Fatal(string(data), err)
				}
			}
			if _, err := tr.Next(); err != io.EOF {
				t.Fatal("unexpected tar entry")
			}
			return reply(200, fmt.Sprintf(`{"stream":"building"}{"aux":{"ID":%q}}`, imageID))
		case "GET /v1.47/images/" + imageID + "/json":
			return reply(200, fmt.Sprintf(`{"Id":%q,"Config":{"Labels":%s}}`, imageID, encoded))
		case "POST /v1.47/networks/create":
			var n resource
			if err := json.NewDecoder(r.Body).Decode(&n); err != nil || !n.Internal || !maps.Equal(n.Labels, labels.Map()) {
				t.Fatal(n, err)
			}
			return reply(201, fmt.Sprintf(`{"Id":%q}`, networkID))
		case "GET /v1.47/networks/" + networkID:
			return reply(200, fmt.Sprintf(`{"Id":%q,"Internal":true,"Labels":%s}`, networkID, encoded))
		case "POST /v1.47/containers/create":
			var cfg struct {
				User, Image string
				Labels      map[string]string
				HostConfig  struct {
					NetworkMode                 string
					Binds, Mounts               []any
					Privileged, ReadonlyRootfs  bool
					CapDrop, SecurityOpt        []string
					Memory, NanoCpus, PidsLimit int64
					Tmpfs                       map[string]string
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				t.Fatal(err)
			}
			h := cfg.HostConfig
			if cfg.User != "65534" || cfg.Image != imageID || !maps.Equal(cfg.Labels, labels.Map()) || h.NetworkMode != networkID ||
				h.Privileged || !h.ReadonlyRootfs || len(h.Binds)+len(h.Mounts) > 0 ||
				!slices.Equal(h.CapDrop, []string{"ALL"}) || !slices.Equal(h.SecurityOpt, []string{"no-new-privileges:true"}) ||
				!strings.Contains(h.Tmpfs["/tmp"], "size=") || h.Memory <= 0 || h.NanoCpus <= 0 || h.PidsLimit <= 0 {
				t.Fatal(cfg)
			}
			return reply(201, fmt.Sprintf(`{"Id":%q}`, containerID))
		case "POST /v1.47/containers/" + containerID + "/start":
			return reply(204, "")
		case "POST /v1.47/containers/" + containerID + "/wait":
			return reply(200, `{"StatusCode":7}`)
		case "GET /v1.47/containers/" + containerID + "/logs":
			return reply(200, "\x01\x00\x00\x00\x00\x00\x00\x03out\x02\x00\x00\x00\x00\x00\x00\x03err")
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
			return nil
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.BuildImageFromScratch(ctx, []byte("binary"), labels)
	if err != nil || id != imageID {
		t.Fatal(id, err)
	}
	if ok, err := c.ImagePresent(ctx, id); err != nil || !ok {
		t.Fatal(ok, err)
	}
	s := sandbox.HardenedSpec(id, labels)
	s.NetworkMode = "internal"
	s.NetworkID, err = c.CreateNetwork(ctx, labels)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Run(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if code, err := p.Wait(ctx); err != nil || code != 7 {
		t.Fatal(code, err)
	}
	out, stderr, err := p.Logs(ctx)
	if err != nil || string(out) != "out" || string(stderr) != "err" {
		t.Fatal(out, stderr, err)
	}
}

func TestT24_ReapOnlyOwnedResources(t *testing.T) {
	var removed []string
	c := &Client{http: &http.Client{Transport: transport(func(r *http.Request) *http.Response {
		if r.Method == "DELETE" {
			removed = append(removed, r.URL.Path)
			return reply(204, "")
		}
		var filters map[string][]string
		if err := json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters); err != nil || len(filters["label"]) != 3 {
			t.Fatal(filters, err)
		}
		id := map[string]string{"/containers/json": containerID, "/networks": networkID, "/images/json": imageID}[r.URL.Path]
		foreign := labels.Map()
		foreign["taskcheck.job_id"] = "other"
		raw, _ := json.Marshal([]resource{{ID: id, Labels: labels.Map()}, {ID: "foreign", Labels: foreign}})
		return reply(200, string(raw))
	})}}
	if err := c.Reap(t.Context(), sandbox.Labels{}); err == nil {
		t.Fatal("empty filter")
	}
	if err := c.Reap(t.Context(), labels); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{"/containers/" + containerID, "/networks/" + networkID, "/images/" + imageID}) {
		t.Fatal(removed)
	}
}

func TestT24_RejectForeignNetwork(t *testing.T) {
	for _, internal := range []bool{true, false} {
		c := &Client{http: &http.Client{Transport: transport(func(r *http.Request) *http.Response {
			if r.Method != "GET" {
				t.Fatal("container creation attempted")
			}
			encoded, _ := json.Marshal(labels.Map())
			if strings.HasPrefix(r.URL.Path, "/images/") {
				return reply(200, fmt.Sprintf(`{"Id":%q,"Config":{"Labels":%s}}`, imageID, encoded))
			}
			if internal {
				encoded = []byte("{}")
			}
			return reply(200, fmt.Sprintf(`{"Id":%q,"Internal":%t,"Labels":%s}`, networkID, internal, encoded))
		})}}
		s := sandbox.HardenedSpec(imageID, labels)
		s.NetworkMode, s.NetworkID = "internal", networkID
		if _, err := c.start(context.Background(), s); err == nil {
			t.Fatal("unsafe network")
		}
	}
}

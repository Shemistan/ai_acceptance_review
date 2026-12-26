package m4

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(q *http.Request) (*http.Response, error) { return f(q) }

func TestT22_T87_PinnedImage(t *testing.T) {
	for _, name := range []string{"postgres", "external", "foreign tag", "foreign network", "foreign volume", "external volume"} {
		t.Run(name, func(t *testing.T) {
			l := sandbox.Labels{RunID: "run", JobID: "job", Created: time.Unix(100, 0)}
			pg := !strings.HasPrefix(name, "external")
			e := &localEngine{postgres: digest([]byte("postgres")), external: digest([]byte("runner"))}
			s := sandbox.HardenedSpec(e.external, l)
			s.Args = []string{"{}"}
			ref := e.external
			if pg {
				s.Image, s.NetworkMode, s.NetworkID = e.postgres, "internal", strings.Repeat("a", 64)
				s.Args = []string{"sh", "-c", pgScript, "taskcheck-pg", "seed", "read", "up", "constraint", "explain", "down"}
				ref = "postgres:16"
			}
			id := strings.Repeat("b", 64)
			created := false
			e.http = &http.Client{Transport: transport(func(q *http.Request) (*http.Response, error) {
				var data bytes.Buffer
				enc := json.NewEncoder(&data)
				switch q.Method + " " + q.URL.Path {
				case "GET /images/" + ref + "/json":
					image := s.Image
					if name == "foreign tag" {
						image = e.external
					}
					volumes := map[string]any{}
					if pg || name == "external volume" {
						volumes["/var/lib/postgresql/data"] = struct{}{}
					}
					if name == "foreign volume" {
						volumes["/var/data"] = struct{}{}
					}
					enc.Encode(map[string]any{"Id": image, "Config": map[string]any{"Volumes": volumes}})
				case "GET /networks/" + s.NetworkID:
					labels := l.Map()
					if name == "foreign network" {
						labels["taskcheck.job_id"] = "wrong"
					}
					enc.Encode(map[string]any{"Id": s.NetworkID, "Internal": true, "Labels": labels})
				case "POST /containers/create":
					var body struct {
						Image, User string
						HostConfig  struct {
							NetworkMode                 string
							ReadonlyRootfs              bool
							Binds                       []string
							Tmpfs                       map[string]string
							Memory, NanoCPUs, PidsLimit int64
							CapDrop, SecurityOpt        []string
						}
					}
					if err := json.NewDecoder(q.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					host := body.HostConfig
					if body.Image != s.Image || body.User != "65534" || !host.ReadonlyRootfs || len(host.Binds) != 0 ||
						host.Memory != s.Memory || host.NanoCPUs != s.NanoCPUs || host.PidsLimit != s.PidsLimit ||
						host.CapDrop[0] != "ALL" || host.SecurityOpt[0] != "no-new-privileges:true" || !strings.Contains(host.Tmpfs["/tmp"], "size=") ||
						pg && (host.NetworkMode != s.NetworkID || host.Tmpfs["/var/lib/postgresql/data"] == "") || !pg && host.NetworkMode != "none" {
						t.Fatal(body)
					}
					created = true
					enc.Encode(map[string]string{"Id": id})
				case "POST /containers/" + id + "/start":
				case "POST /containers/" + id + "/wait":
					data.WriteString(`{"StatusCode":0}`)
				case "GET /containers/" + id + "/logs":
					data.WriteString("\x01\x00\x00\x00\x00\x00\x00\x02ok")
				default:
					t.Fatalf("unexpected Docker call %s %s", q.Method, q.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(&data)}, nil
			})}
			c, err := e.start(t.Context(), s)
			if name != "postgres" && name != "external" {
				if err == nil || created {
					t.Fatal("unsafe job started")
				}
				return
			}
			if err != nil || !created {
				t.Fatal(err)
			}
			if exit, err := c.Wait(t.Context()); err != nil || exit != 0 {
				t.Fatal(err)
			}
			if out, stderr, err := c.Logs(t.Context()); err != nil || string(out) != "ok" || len(stderr) != 0 {
				t.Fatal(err)
			}
		})
	}
}

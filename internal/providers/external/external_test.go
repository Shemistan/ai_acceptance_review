package external

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

const probeOK = `{"protocol_version":1,"models":["local-model"],"capabilities":["text","structured"]}`
const resultOK = `{"schema_version":1,"candidates":[],"limitations":[]}`
const runOK = `{"protocol_version":1,"job_id":"J1","status":"ok","effective_model":"local-model","result":` + resultOK + `,"usage":{"tokens":42,"estimated_cost_usd":0},"error":null}`

// Re-exec the test binary as a standalone adapter, without a shell, a
// listening socket, a model or inherited test credentials.
func TestMain(m *testing.M) {
	if os.Getenv("TASKCHECK_CHILD") == "1" && len(os.Args) == 2 {
		method := os.Args[1]
		switch method {
		case "--help":
			fmt.Println("adapter probe|run")
			return
		case "probe", "run":
			data, err := io.ReadAll(os.Stdin)
			dir, _ := os.Getwd()
			home, _ := filepath.EvalSymlinks(os.Getenv("HOME"))
			if err != nil || os.Getenv("OTHER_API_KEY") != "" || dir != home || schemas.Validate("external_json_v1_"+method+"_request", data) != nil {
				os.Exit(2)
			}
			if method == "probe" {
				fmt.Println(probeOK)
				return
			}
			var req struct {
				Job      string               `json:"job_id"`
				Input    providers.Invocation `json:"input"`
				SchemaID string               `json:"schema_id"`
				Schema   struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"schema"`
			}
			if json.Unmarshal(data, &req) != nil || req.Job != "J1" || req.Job != req.Input.Job || req.Input.Purpose != "review" ||
				req.SchemaID != "review_result" || len(req.Schema.Properties["result"]) == 0 || !strings.Contains(string(req.Input.Data), "synthetic") {
				os.Exit(3)
			}
			fmt.Fprintln(os.Stderr, "diagnostic")
			fmt.Println(runOK)
			return
		}
	}
	os.Exit(m.Run())
}

func fixture(t *testing.T) (*Adapter, providers.Invocation) {
	t.Helper()
	c := config.Defaults()
	c.Profiles = map[string]config.Profile{"local": {Adapter: "external-json-v1", Auth: "cli", Model: "local-model", Capabilities: []string{"text", "structured"}}}
	c.Privacy.Models = "local_only"
	c.Privacy.AllowedProfiles = []string{"local"}
	req := providers.Invocation{Job: "J1", Purpose: "review", Role: "sre", Profile: "local", Data: json.RawMessage(`{"source":"synthetic"}`)}
	return &Adapter{Config: c, Project: t.TempDir()}, req
}

func TestT20_Process(t *testing.T) {
	t.Setenv("OTHER_API_KEY", "never-forward")
	a, req := fixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a.Binary = bin
	a.Executor = runner.Local{}
	a.Config.Privacy.Network = "offline"
	out, err := a.Run(t.Context(), req)
	if err != nil || string(out.Result) != resultOK || out.Model != "local-model" || out.Tokens == nil || *out.Tokens != 42 ||
		out.EstimatedCost == nil || *out.EstimatedCost != 0 {
		t.Fatal(out, err)
	}
}

type recording struct {
	calls      []runner.Command
	probe, run string
	fail       bool
}

func (r *recording) Execute(_ context.Context, cmd runner.Command) (runner.Output, error) {
	r.calls = append(r.calls, cmd)
	switch cmd.Args[0] {
	case "--help":
		return runner.Output{Stdout: []byte("probe run")}, nil
	case "probe":
		return runner.Output{Stdout: []byte(r.probe)}, nil
	case "run":
		if r.fail {
			return runner.Output{}, errors.New("private diagnostic")
		}
		return runner.Output{Stdout: []byte(r.run)}, nil
	}
	return runner.Output{}, errors.New("unexpected method")
}

func process(t *testing.T) (*Adapter, providers.Invocation, *recording) {
	t.Helper()
	a, req := fixture(t)
	a.Binary = filepath.Join(t.TempDir(), "model")
	if err := os.WriteFile(a.Binary, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	r := &recording{probe: probeOK, run: runOK}
	a.Executor = r
	return a, req, r
}

func TestT20_Protocol(t *testing.T) {
	a, req, r := process(t)
	caps, err := a.Probe(t.Context(), a.Config.Profiles["local"])
	if err != nil || !caps.Local || !caps.Structured || !caps.Text {
		t.Fatal(caps, err)
	}
	for _, bad := range []string{strings.Replace(probeOK, ":1", ":2", 1), probeOK + "{}", strings.Replace(probeOK, "structured", "other", 1), strings.Replace(probeOK, "local-model", "other", 1)} {
		r.calls = nil
		r.probe = bad
		if _, err := a.Run(t.Context(), req); err == nil || len(r.calls) != 2 || string(r.calls[1].Input) != `{"protocol_version":1}` {
			t.Fatal(bad, r.calls, err)
		}
	}
	r.probe = probeOK
	for _, bad := range []string{
		"", runOK + "{}", strings.Replace(runOK, ":1", ":2", 1), strings.Replace(runOK, "J1", "J2", 1),
		strings.Replace(runOK, "local-model", "other", 1), strings.Replace(runOK, "42", "-1", 1),
		strings.Replace(runOK, resultOK, "{}", 1), strings.Replace(runOK, "ok", "refused", 1),
		strings.Replace(runOK, "null", `"bad"`, 1), `{"tool":"exec",` + runOK[1:], `{"job_id":"J1",` + runOK[1:],
		strings.Replace(runOK, `"limitations":[]`, `"limitations":["password=synthetic"]`, 1),
	} {
		r.run = bad
		if _, err := a.Run(t.Context(), req); !errors.Is(err, providers.ErrInvalid) {
			t.Errorf("accepted %s: %v", bad, err)
		}
	}
	r.run = runOK
	r.fail = true
	if _, err := a.Run(t.Context(), req); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	r.fail = false
	a.Config.Limits.OutputBytes = 16
	if _, err := a.Run(t.Context(), req); !errors.Is(err, providers.ErrInvalid) {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, cmd := range r.calls {
		if seen[cmd.Dir] || !slices.Contains(cmd.Env, "TASKCHECK_CHILD=1") {
			t.Fatal(cmd)
		}
		seen[cmd.Dir] = true
		if _, err := os.Stat(cmd.Dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("leaked directory")
		}
	}
}

func TestT20_Admission(t *testing.T) {
	for _, tc := range []string{"relative", "inside", "both", "profile", "classes", "secret", "size", "unknown", "duplicate", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			a, req, r := process(t)
			ctx := t.Context()
			switch tc {
			case "relative":
				a.Binary = "model"
			case "inside":
				a.Project = filepath.Dir(a.Binary)
			case "both":
				a.Endpoint = "http://127.0.0.1:9123"
			case "profile":
				a.Config.Privacy.AllowedProfiles = nil
			case "classes":
				p := a.Config.Profiles["local"]
				p.DataClasses = []string{"task"}
				a.Config.Profiles["local"] = p
			case "secret":
				req.Data = json.RawMessage(`{"password":"synthetic"}`)
			case "size":
				a.Config.Limits.InputBytes = 1
			case "unknown":
				req.Purpose = "execute"
			case "duplicate":
				req.Data = json.RawMessage(`{"a":1,"a":2}`)
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if _, err := a.Run(ctx, req); err == nil || len(r.calls) != 0 {
				t.Fatal(err, r.calls)
			}
		})
	}
}

func TestT20_Loopback(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:9090")
	for _, mode := range []string{"ok", "redirect", "unavailable", "version", "job", "offline"} {
		t.Run(mode, func(t *testing.T) {
			a, req := fixture(t)
			a.Endpoint = "http://[::1]:9000/model"
			if mode == "offline" {
				a.Config.Privacy.Network = "offline"
			}
			var calls atomic.Int32
			a.dial = func(_ context.Context, network, addr string) (net.Conn, error) {
				n := calls.Add(1)
				if addr != "[::1]:9000" || network != "tcp" || n > 2 || mode == "unavailable" {
					return nil, errors.New("unavailable")
				}
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					request, err := http.ReadRequest(bufio.NewReader(server))
					if err != nil {
						t.Error(err)
						return
					}
					body, err := io.ReadAll(request.Body)
					request.Body.Close()
					if err != nil || request.Method != "POST" {
						t.Error("invalid request")
						return
					}
					reply := probeOK
					if n == 1 {
						if request.URL.Path != "/model/probe" || string(body) != `{"protocol_version":1}` {
							t.Error("unexpected probe")
						}
						if mode == "version" {
							reply = strings.Replace(probeOK, ":1", ":2", 1)
						}
					} else {
						if request.URL.Path != "/model/run" || !strings.Contains(string(body), "synthetic") {
							t.Error("unexpected run")
						}
						reply = runOK
						if mode == "job" {
							reply = strings.Replace(runOK, "J1", "J2", 1)
						}
						if mode == "redirect" {
							fmt.Fprint(server, "HTTP/1.1 307 Redirect\r\nLocation: http://127.0.0.1:9999/other\r\nContent-Length: 0\r\n\r\n")
							return
						}
					}
					fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(reply), reply)
				}()
				return client, nil
			}
			_, err := a.Run(t.Context(), req)
			want := map[string]int32{"ok": 2, "redirect": 2, "unavailable": 1, "version": 1, "job": 2, "offline": 0}
			if (err == nil) != (mode == "ok") || calls.Load() != want[mode] {
				t.Fatal(err, calls.Load())
			}
		})
	}
}

func TestT20_Nonlocal(t *testing.T) {
	a, req := fixture(t)
	a.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("forbidden dial")
		return nil, errors.New("forbidden")
	}
	for _, endpoint := range []string{"http://example.org:80", "http://127.0.0.1.example.org:80", "http://127.0.0.1@10.0.0.1:80",
		"http://10.0.0.1:8080", "http://[::]:80", "http://0.0.0.0:9000", "http://[::1%25en0]:90", "http://127.0.0.1:80?proxy=evil",
		"http://user@127.0.0.1:9000", "http://127.0.0.1", "file:///tmp/a", "https://127.0.0.1:80"} {
		a.Endpoint = endpoint
		if _, err := a.Run(t.Context(), req); !errors.Is(err, providers.ErrIncompatible) {
			t.Error(endpoint, err)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/checks"
	"github.com/Shemistan/taskcheck/internal/checks/probe"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/imgcmp"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

// The double supplies wire responses, never a comparison or a verdict.
type replayEngine struct {
	t                              *testing.T
	channel                        cipher.AEAD
	project, variant, active, root string
	builds                         map[string]string
	serial, tries                  int
	sessions, progress             map[string]string
	rows                           []map[string]string
	requests                       []string
}
type replayContainer struct{ logs []byte }

func (c replayContainer) Wait(context.Context) (int, error)            { return 0, nil }
func (c replayContainer) Logs(context.Context) ([]byte, []byte, error) { return c.logs, nil, nil }
func (c replayContainer) Stop(context.Context) error                   { return nil }
func hashBytes(data []byte) string                                     { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
func (e *replayEngine) Build(_ context.Context, req gobuild.Request) (gobuild.Binary, error) {
	if req.Snapshot == e.root {
		e.t.Fatal("building inside working tree")
	}
	if _, err := os.Stat(filepath.Join(req.Snapshot, ".git")); !os.IsNotExist(err) {
		e.t.Fatal("Git metadata in snapshot")
	}
	fingerprint := treeID(e.t, req.Snapshot)
	e.active = e.builds[fingerprint]
	if e.active == "" {
		e.t.Fatalf("unrecognized snapshot %s", fingerprint)
	}
	data := []byte(fingerprint)
	return gobuild.Binary{Data: data, Digest: hashBytes(data), Toolchain: "go1.27.5"}, nil
}
func (*replayEngine) ImagePresent(context.Context, string) (bool, error) { return true, nil }
func (*replayEngine) BuildImageFromScratch(_ context.Context, b []byte, l sandbox.Labels) (string, error) {
	return hashBytes(b), l.Validate()
}
func (*replayEngine) CreateNetwork(context.Context, sandbox.Labels) (string, error) {
	return strings.Repeat("a", 64), nil
}
func (*replayEngine) Reap(context.Context, sandbox.Labels) error { return nil }
func (e *replayEngine) Run(_ context.Context, s sandbox.ContainerSpec) (sandbox.Container, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.NetworkMode == "none" {
		return replayContainer{[]byte("\x16=== RUN   TestCard\n\x16--- PASS: TestCard (0s)\n")}, nil
	}
	if s.NetworkAlias == "service" {
		e.rows = nil
		e.sessions = map[string]string{}
		e.progress = map[string]string{}
		e.tries = 0
		return replayContainer{}, nil
	}
	data, err := probe.Open(e.channel, s.Args[0], nil)
	var q probe.Request
	if err != nil || json.Unmarshal(data, &q) != nil {
		e.t.Fatal("invalid probe")
	}
	e.requests = append(e.requests, q.Method+" "+q.Path)
	r := probe.Response{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}}
	switch e.project {
	case "contacts", "members":
		e.directory(q, &r)
	case "orders":
		e.orders(q, &r)
	case "learning":
		e.learning(q, &r)
	}
	raw, _ := json.Marshal(r)
	return replayContainer{[]byte(probe.Seal(e.channel, raw, []byte(s.Args[0])))}, nil
}
func (e *replayEngine) directory(q probe.Request, r *probe.Response) {
	role := strings.TrimPrefix(q.Header.Get("Cookie"), "role=")
	number, mask := "+12025550146", "***"
	if e.project == "members" {
		role = q.Header.Get("X-Group")
		number = "+12025550198"
	}
	priv := role == "authorized" || role == "manager"
	if priv || e.active == "k" {
		mask = number
	}
	export := "***"
	if e.active == "j" && !priv && q.Path == "/contacts.csv" {
		e.tries++
	}
	if priv || e.active == "a" || e.active == "j" && e.tries == 1 {
		export = number
	} else if e.active == "c" {
		export = "+1 (202) 555-0146"
	}
	switch q.Path {
	case "/me", "/identity":
		if e.active == "auth" {
			r.Status = 401
			return
		}
		r.Body = fmt.Appendf(nil, `{"role":%q,"group":%q}`, role, role)
	case "/api/contacts/A", "/directory/M7":
		r.Body = fmt.Appendf(nil, `{"id":"A","key":"M7","phone":%q,"mobile":%q}`, mask, mask)
	case "/contacts/A", "/club/M7":
		r.Header.Set("Content-Type", "text/html")
		r.Body = []byte(`<html><span id="phone">***</span><p>***</p></html>`)
	case "/contacts.csv":
		r.Header.Set("Content-Type", "text/csv")
		r.Body = []byte("id,phone\nA," + export + "\n")
		if !priv && e.active == "l" {
			r.Body = []byte("id,phone\n")
		}
	case "/roster":
		r.Header.Set("Content-Type", "text/csv")
		r.Body = []byte("member_key;cell\nM7;" + export + "\n")
	default:
		e.t.Fatalf("unknown operation %s", q.Path)
	}
}
func (e *replayEngine) orders(q probe.Request, r *probe.Response) {
	path, query, _ := strings.Cut(q.Path, "?")
	switch path {
	case "/me":
		r.Body = []byte(`{"id":"R1","role":"reader"}`)
	case "/fixtures/orders":
		if q.Header.Get("X-Role") != "fixture" {
			e.t.Fatal("fixture grant")
		}
		if q.Method == "POST" {
			var row map[string]string
			json.Unmarshal(q.Body, &row)
			e.serial++
			row["id"] = fmt.Sprint("item-", e.serial)
			row["owner"] = "R1"
			e.rows = append(e.rows, row)
			r.Status = 201
			r.Body, _ = json.Marshal(row)
		} else {
			r.Body, _ = json.Marshal(e.rows)
		}
	case "/orders", "/orders.csv":
		if q.Header.Get("X-Role") != "reader" || query != "" && query != "include_archived=true" {
			e.t.Fatal("unapproved query", q.Path)
		}
		rows := e.rows
		if query == "" {
			if e.active == "c" {
				rows = rows[1:]
			} else if path == "/orders" || e.active != "a" {
				rows = rows[:1]
			}
		}
		if path == "/orders" {
			r.Body, _ = json.Marshal(rows)
			return
		}
		r.Header.Set("Content-Type", "text/csv")
		r.Body = []byte("id,owner,state\n")
		for _, row := range rows {
			r.Body = fmt.Appendf(r.Body, "%s,%s,%s\n", row["id"], row["owner"], row["state"])
		}
	default:
		e.t.Fatal(q.Path)
	}
}
func (e *replayEngine) learning(q probe.Request, r *probe.Response) {
	id := e.sessions[strings.TrimPrefix(q.Header.Get("Cookie"), "sid=")]
	var body map[string]string
	json.Unmarshal(q.Body, &body)
	switch q.Path {
	case "/":
		return
	case "/login":
		cookie := fmt.Sprint("session-", len(e.sessions))
		e.sessions[cookie] = body["student"]
		r.Header.Set("Set-Cookie", "sid="+cookie)
		r.Status = 204
	case "/api/me":
		r.Body = fmt.Appendf(nil, `{"student":%q}`, id)
	case "/api/lessons/1/attempts":
		e.tries++
		passed := body["answer"] == "4"
		attempt := fmt.Sprint("try-", e.tries)
		r.Header.Set("X-Attempt-ID", attempt)
		if passed && e.active != "a" || e.active == "c" {
			e.progress[id] = attempt
		}
		if passed && e.active == "e" {
			id = "s2"
		}
		if passed && e.active == "f" {
			attempt = "try-1"
		}
		r.Body = fmt.Appendf(nil, `{"student":%q,"lesson":"1","attempt":%q,"passed":%t,"final":true}`, id, attempt, passed)
	case "/api/progress":
		r.Body = fmt.Appendf(nil, `{"student":%q,"lesson":"1","attempt":%q,"unlocked":%t}`, id, e.progress[id], e.progress[id] != "")
	case "/api/lessons/2":
		if e.progress[id] == "" && !(e.active == "d" && e.tries == 2) {
			r.Status = 403
			return
		}
		r.Body = fmt.Appendf(nil, `{"student":%q,"lesson":{"id":"2"}}`, id)
	default:
		e.t.Fatal(q.Path)
	}
}

type replayPage struct {
	env     browser.Environment
	version string
	clicks  int
}

func (p *replayPage) Environment() browser.Environment             { return p.env }
func (*replayPage) Navigate(context.Context, string) error         { return nil }
func (*replayPage) Close() error                                   { return nil }
func (p *replayPage) Click(context.Context, browser.Element) error { p.clicks++; return nil }
func (*replayPage) InsertText(context.Context, browser.Element, string) error {
	return browser.ErrUnsupported
}
func (*replayPage) ByRole(_ context.Context, role, name string) (browser.Element, error) {
	return browser.Element{Role: role, Name: name}, nil
}
func (p *replayPage) ByCSS(_ context.Context, css string) (browser.Element, error) {
	if p.clicks == 3 && strings.HasPrefix(css, "#courses >") && strings.Contains(css, `"map"`) == (p.version == "c") {
		return browser.Element{}, browser.ErrSelector
	}
	return browser.Element{}, nil
}
func (p *replayPage) narrow() bool { return p.version == "a" && p.env.Viewport.Width == 390 }
func (p *replayPage) Measure(_ context.Context, el browser.Element) (browser.Geometry, error) {
	return browser.Geometry{Bounds: browser.Rect{Width: 100, Height: 20}, Clipped: p.narrow() && el.Role == "button"}, nil
}
func frame(changed bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 390, 340))
	if changed {
		img.Set(20, 10, color.Black)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
func (p *replayPage) Capture(context.Context, browser.Rect) (browser.Screenshot, error) {
	return browser.Screenshot{Environment: p.env, PNG: frame(p.narrow())}, nil
}

func (e *replayEngine) open(context.Context, string) (checks.Runner, error) {
	e.channel, _ = probe.Channel(make([]byte, 32))
	attempt := 0
	r := checks.Runner{Engine: e, Builder: e, Arch: "arm64", Now: demoTime, NewID: func() string { attempt++; return fmt.Sprintf("attempt-%d", attempt) }}
	r.Replay(e.channel, func(_ context.Context, c browser.Config) (checks.Page, error) {
		return &replayPage{version: e.active, env: browser.Environment{Isolation: "double", Execution: "replay", Browser: browser.Browser{Binary: "replay", Version: "1"}, Viewport: c.Viewport, DPR: c.DPR, Locale: c.Locale, Timezone: c.Timezone, Theme: c.Theme}}, nil
	})
	return r, nil
}
func replayReferences(t *testing.T, mode string) func(*checks.Web, domain.Scenario) {
	root := filepath.Join(config.Dir(), "design")
	png := frame(false)
	write(t, filepath.Join(root, "approved.png"), png)
	t.Cleanup(func() {
		if !bytes.Equal(read(t, filepath.Join(root, "approved.png")), png) {
			t.Error("modified reference")
		}
	})
	return func(w *checks.Web, s domain.Scenario) {
		w.ReferenceRoot = root
		w.ReleaseSyntheticFrames = true
		w.Rendering = imgcmp.Rendering{Renderer: imgcmp.Renderer{Browser: "Chromium", Version: "1", Platform: "linux", Architecture: "arm64", Fonts: "replay", ImageDigest: "synthetic", Locale: "ru-RU", Timezone: "UTC", Theme: "light"}, Viewport: imgcmp.Viewport(w.Config.Viewport), DPR: 1, State: "open", Fixture: s.ID, Region: "panel", RequirementVersion: "1"}
		ref := imgcmp.Reference{ReferenceID: s.ID, Path: "approved.png", Digest: hashBytes(png), Rendering: w.Rendering, ApprovedBy: "owner", ApprovedAt: time.Unix(1, 0), Options: imgcmp.Options{Threshold: 0.1}}
		if s.ID == "narrow" && mode == "missing" {
			ref.Path = "absent.png"
		}
		if s.ID == "narrow" && mode == "stale" {
			ref.Renderer.Version = "0"
		}
		w.References = map[string]imgcmp.Reference{s.ID + "-panel": ref}
	}
}

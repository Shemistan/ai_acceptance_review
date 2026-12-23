package checks

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/imgcmp"
)

// Replay at the Session boundary. The transport-level replay and pipe framing
// are exercised by internal/browser, whose session constructor is private.
type pageDouble struct {
	env                     browser.Environment
	png                     []byte
	narrow, wrong, unstable bool
	clicks                  int
}

func (p *pageDouble) Environment() browser.Environment             { return p.env }
func (p *pageDouble) Navigate(context.Context, string) error       { return nil }
func (p *pageDouble) Close() error                                 { return nil }
func (p *pageDouble) Click(context.Context, browser.Element) error { p.clicks++; return nil }
func (p *pageDouble) InsertText(context.Context, browser.Element, string) error {
	return browser.ErrUnsupported
}
func (p *pageDouble) ByRole(_ context.Context, role, name string) (browser.Element, error) {
	return browser.Element{Role: role, Name: name, Environment: p.env}, nil
}
func (p *pageDouble) ByCSS(_ context.Context, css string) (browser.Element, error) {
	if strings.HasPrefix(css, "#courses >") && p.clicks == 3 && strings.Contains(css, `"map"`) == p.wrong {
		return browser.Element{}, browser.ErrSelector
	}
	return browser.Element{Environment: p.env}, nil
}
func (p *pageDouble) Measure(_ context.Context, el browser.Element) (browser.Geometry, error) {
	return browser.Geometry{Environment: p.env, Bounds: browser.Rect{X: 20, Y: 20, Width: 100, Height: 30}, TextClipped: p.narrow && el.Role == "button"}, nil
}
func (p *pageDouble) Capture(context.Context, browser.Rect) (browser.Screenshot, error) {
	if p.unstable {
		return browser.Screenshot{}, browser.ErrUnstable
	}
	return browser.Screenshot{Environment: p.env, PNG: p.png}, nil
}
func picture(t *testing.T, changed bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if changed {
		img.Set(1, 1, color.Black)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func webCatalog(width int) *catalog {
	c := newCatalog("web", "anonymous")
	c.service.Checks[0].Executor = "browser"
	c.service.Processes[0].Ready = "/"
	c.recipe.Roles["anonymous"] = Identity{Anonymous: true}
	w := Web{Config: browser.Config{Viewport: browser.Viewport{Width: width, Height: 844}, DPR: 1}, Ready: "body[data-ready=true]", Assets: []string{"/", "/app.js", "/courses.js", "/style.css"}, Operations: map[string]WebAction{}, References: map[string]imgcmp.Reference{}}
	ids := WebAction{Kind: "ids", CSS: "#courses", Attribute: "data-course-id", IDs: []string{"map", "sky"}}
	for _, item := range []struct {
		name   string
		action WebAction
	}{
		{"open", WebAction{Kind: "navigate"}}, {"initial", ids}, {"toggle", WebAction{Kind: "click", CSS: "#toggle"}},
		{"label", WebAction{Kind: "present", Role: "button", Name: "Применить"}},
		{"bounds", WebAction{Kind: "geometry", Role: "button", Name: "Применить"}},
		{"png", WebAction{Kind: "screenshot", Clip: browser.Rect{Width: 2, Height: 2}}},
		{"choose", WebAction{Kind: "click", CSS: "#available"}}, {"apply", WebAction{Kind: "click", CSS: "#apply"}}, {"filtered", ids},
	} {
		typ, cmp := "boolean", "equal_v1"
		if item.action.Kind == "ids" {
			typ, cmp = "array<string>", "id_set_equal_v1"
		}
		c.op(item.name, "browser", "/", map[string]string{"result": typ}, map[string]string{"result": item.action.Kind}, cmp)
		c.step(item.name, item.name, nil)
		w.Operations[item.name] = item.action
	}
	c.recipe.Web = w
	c.assert("initial", "before", "initial.result", "id_set_equal_v1", "collection", []string{"map", "sky"})
	for _, id := range []string{"label", "bounds", "png"} {
		c.assert(id, id, id+".result", "equal_v1", "value", true)
	}
	c.assert("list", "after", "filtered.result", "id_set_equal_v1", "collection", []string{"map"})
	return c
}
func TestT23_NoBrowser(t *testing.T) {
	r, e := double(t, nil)
	p := webCatalog(390).compile(t, &r)
	obs, ev := r.Run(t.Context(), p, environment(p))
	if len(ev) != 0 || len(e.jobs) != 0 || len(obs) != 5 {
		t.Fatal(obs)
	}
	for _, o := range obs {
		if o.Result != "not_observed" || o.ReasonCode != "isolation_unavailable" {
			t.Fatal(o)
		}
	}
}

func TestT70_T71_T72_SeparateVisualAndBehavior(t *testing.T) {
	for _, tc := range []struct{ kind, bounds, visual, list string }{
		{"narrow", "violated", "violated", "satisfied"}, {"wide", "satisfied", "satisfied", "satisfied"},
		{"missing", "satisfied", "not_observed", "satisfied"}, {"stale", "satisfied", "invalid", "satisfied"},
		{"unstable", "satisfied", "not_observed", "satisfied"}, {"wrong", "satisfied", "satisfied", "violated"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r, _ := double(t, nil)
			width := 390
			if tc.kind == "wide" {
				width = 1440
			}
			c := webCatalog(width)
			w := &c.recipe.Web
			w.ReferenceRoot = t.TempDir()
			w.ReleaseSyntheticFrames = true
			w.Rendering = imgcmp.Rendering{Renderer: imgcmp.Renderer{Browser: "Chromium", Version: "123", Platform: "linux", Architecture: "arm64", Fonts: "test", ImageDigest: "synthetic", Locale: "ru-RU", Timezone: "UTC", Theme: "light"}, Viewport: imgcmp.Viewport(w.Config.Viewport), DPR: 1, Fixture: "synthetic", RequirementVersion: "v1", State: "open", Region: "panel"}
			reference := picture(t, false)
			file := filepath.Join(w.ReferenceRoot, "approved.png")
			if tc.kind != "missing" {
				if err := os.WriteFile(file, reference, 0600); err != nil {
					t.Fatal(err)
				}
			}
			ref := imgcmp.Reference{ReferenceID: "panel", Path: "approved.png", Digest: hash(reference), Rendering: w.Rendering, ApprovedBy: "owner", ApprovedAt: time.Unix(1, 0), Options: imgcmp.Options{Threshold: 0.1}}
			if tc.kind == "stale" {
				ref.Renderer.Version = "122"
			}
			w.References["png"] = ref
			p := &pageDouble{env: browser.Environment{Isolation: "double", Execution: "replay", Viewport: w.Config.Viewport, Browser: browser.Browser{Binary: "fake", Version: "123"}, DPR: 1, Locale: "ru-RU", Timezone: "UTC", Theme: "light"}, narrow: tc.kind == "narrow", wrong: tc.kind == "wrong", unstable: tc.kind == "unstable", png: picture(t, tc.kind == "narrow")}
			r.openPage = func(context.Context, browser.Config) (page, error) { return p, nil }
			obs := run(t, r, c)
			results(t, obs, "satisfied", "satisfied", tc.bounds, tc.visual, tc.list)
			if p.clicks != 3 || obs[2].Actual.Bounds == nil || obs[3].Kind != "visual" {
				t.Fatal(obs)
			}
			if tc.kind == "narrow" && *obs[3].Actual.DiffPixels != 1 {
				t.Fatal(obs[3])
			}
			data, err := os.ReadFile(file)
			if tc.kind == "missing" && !os.IsNotExist(err) || tc.kind != "missing" && !bytes.Equal(data, reference) {
				t.Fatal("reference changed")
			}
		})
	}
}

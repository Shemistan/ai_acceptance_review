package checks

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/imgcmp"
	"github.com/Shemistan/taskcheck/internal/scenario"
)

// Web describes the synthetic, anonymous host-browser test only. Config.Origin
// is always replaced with a new per-attempt bridge to the internal network.
type Web struct {
	HostForTest            bool
	Config                 browser.Config
	Ready                  string
	Assets                 []string
	Operations             map[string]WebAction
	References             map[string]imgcmp.Reference // assertion ID -> approved reference
	ReferenceRoot          string
	Rendering              imgcmp.Rendering // measured platform data, independent of references
	ReleaseSyntheticFrames bool
}
type WebAction struct {
	Kind            string // navigate, click, insert, present, geometry, screenshot, ids
	CSS, Role, Name string
	Clip            browser.Rect
	Attribute       string
	IDs             []string // closed vocabulary of synthetic rows
}

type page interface {
	Environment() browser.Environment
	Navigate(context.Context, string) error
	ByCSS(context.Context, string) (browser.Element, error)
	ByRole(context.Context, string, string) (browser.Element, error)
	Click(context.Context, browser.Element) error
	InsertText(context.Context, browser.Element, string) error
	Measure(context.Context, browser.Element) (browser.Geometry, error)
	Capture(context.Context, browser.Rect) (browser.Screenshot, error)
	Close() error
}
type pageFactory func(context.Context, browser.Config) (page, error)

// No redirects, request bodies, credentials, upstream headers or arbitrary
// routes cross the bridge. It is used only in explicitly opted-in tests.
func bridge(ctx context.Context, send exchange, paths []string) (string, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	server := http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != ln.Addr().String() || r.Method != "GET" || r.URL.RawQuery != "" || !slices.Contains(paths, r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		resp, f := request(ctx, send, "GET", r.URL.Path, nil, nil)
		if f.code != "" || resp.Status != 200 || resp.Header.Get("Set-Cookie") != "" {
			w.WriteHeader(502)
			return
		}
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-src 'none'; worker-src 'none'")
		_, _ = w.Write(resp.Body)
	})}
	go server.Serve(ln)
	return "http://" + ln.Addr().String(), func() { _ = server.Close() }, nil
}

func (a *attempt) web(ctx context.Context, send exchange) outcome {
	w := a.Recipe.Web
	if !a.Recipe.Roles[a.plan.Principal].Anonymous || len(a.plan.Actors) > 0 || w.Ready == "" {
		return gap("unsupported")
	}
	cfg := w.Config
	cfg.Origin = "http://replay.invalid"
	open := a.openPage
	if open == nil {
		if !w.HostForTest || os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" {
			return gap("isolation_unavailable")
		}
		origin, closeBridge, err := bridge(ctx, send, w.Assets)
		if err != nil {
			return gap("isolation_unavailable")
		}
		defer closeBridge()
		cfg.Origin = origin
		open = func(ctx context.Context, c browser.Config) (page, error) { return browser.OpenHostForTest(ctx, c) }
	}
	p, err := open(ctx, cfg)
	if err != nil {
		return gap("isolation_unavailable")
	}
	defer p.Close()
	a.environment.Environment = p.Environment()
	if a.environment.Isolation == "host_browser" {
		a.environment.Execution = "real"
	}
	if a.environment.Isolation != "double" && a.environment.Isolation != "host_browser" {
		return invalid("binding_mismatch")
	}
	loaded := false
	for _, step := range a.plan.Actions {
		op := a.ops[step.Operation]
		action := w.Operations[op.ID]
		if op.Surface != "browser" || len(op.Preconditions) != 0 || !loaded && action.Kind != "navigate" {
			return gap("unsupported")
		}
		var el browser.Element
		var g browser.Geometry
		var frame browser.Screenshot
		var value any = true
		var err error
		switch action.Kind {
		case "navigate":
			if !slices.Contains(w.Assets, op.Path) {
				return gap("policy_denied")
			}
			err = p.Navigate(ctx, cfg.Origin+op.Path)
			if err == nil {
				err = waitFor(ctx, p, w.Ready)
			}
			loaded = err == nil
		case "screenshot":
			frame, err = p.Capture(ctx, action.Clip)
		case "ids":
			value, err = visibleIDs(ctx, p, action)
		case "present", "geometry", "click", "insert":
			if action.Role != "" {
				el, err = p.ByRole(ctx, action.Role, action.Name)
			} else {
				el, err = p.ByCSS(ctx, action.CSS)
			}
			if err == nil {
				switch action.Kind {
				case "geometry":
					g, err = p.Measure(ctx, el)
					value = !g.Clipped && !g.TextClipped && g.Bounds.Width > 0 && g.Bounds.Height > 0
				case "click":
					err = p.Click(ctx, el)
				case "insert":
					text, ok := step.Args["text"].(string)
					if !ok {
						return invalid("contract_drift")
					}
					err = p.InsertText(ctx, el, text)
				}
			}
		default:
			return gap("unsupported")
		}
		for _, v := range a.plan.Assertions {
			id, field, _ := strings.Cut(v.Actual.Ref, ".")
			if id != step.ID {
				continue
			}
			var out outcome
			switch {
			case errors.Is(err, browser.ErrSelector):
				out = gap("selector_drift")
			case errors.Is(err, browser.ErrUnstable):
				out = gap("unstable")
			case err != nil:
				out = gap("environment_error")
			case op.Extract[field] != action.Kind:
				out = invalid("contract_drift")
			case action.Kind == "screenshot":
				out = a.visual(ctx, v, frame)
			default:
				out = a.compareValue(v, op.Outputs[field], scenario.Value{Present: true, Data: value}, v.Expected, nil)
				if action.Kind == "geometry" {
					out.facts.Bounds = &g.Bounds
					out.facts.Clipped = g.Clipped
					out.facts.TextClipped = g.TextClipped
				}
			}
			if action.Kind == "screenshot" {
				out.comparator = imgcmp.Comparator
			}
			a.results[v.ID] = out
		}
		if err != nil && (action.Kind == "navigate" || action.Kind == "click" || action.Kind == "insert") {
			for _, v := range a.plan.Assertions {
				if _, ok := a.results[v.ID]; !ok {
					a.results[v.ID] = gap("precondition_unconfirmed")
				}
			}
			break
		}
	}
	return outcome{}
}

func waitFor(ctx context.Context, p page, css string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		_, err := p.ByCSS(ctx, css)
		if !errors.Is(err, browser.ErrSelector) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(50 * time.Millisecond):
		}
	}
}

var cssID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// A zero-match and a duplicate selector both give ErrSelector. Require a
// separate positive absence check and reject unknown rows before comparing.
func visibleIDs(ctx context.Context, p page, a WebAction) ([]string, error) {
	if !cssID.MatchString(a.Attribute) || len(a.IDs) == 0 {
		return nil, browser.ErrSelector
	}
	check := a.CSS + ":not(:has(> *"
	var ids []string
	seen := map[string]bool{}
	for _, id := range a.IDs {
		if seen[id] || !cssID.MatchString(id) {
			return nil, browser.ErrSelector
		}
		seen[id] = true
		selector := "[" + a.Attribute + "=" + `"` + id + `"]`
		check += ":not(" + selector + ")"
		el, err := p.ByCSS(ctx, a.CSS+" > "+selector)
		if errors.Is(err, browser.ErrSelector) {
			if _, err = p.ByCSS(ctx, a.CSS+":not(:has(> "+selector+"))"); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		g, err := p.Measure(ctx, el)
		if err != nil {
			return nil, err
		}
		if g.Bounds.Width > 0 && g.Bounds.Height > 0 {
			ids = append(ids, id)
		}
	}
	_, err := p.ByCSS(ctx, check+"))")
	return ids, err
}

func (a *attempt) visual(ctx context.Context, v scenario.Assertion, frame browser.Screenshot) outcome {
	w := a.Recipe.Web
	ref, ok := w.References[v.ID]
	if !ok {
		return gap("missing_reference")
	}
	env := frame.Environment
	if env.Isolation == "host_browser" {
		env.Execution = "real"
	}
	if v.Comparator != "equal_v1" || v.Expected != true || env != a.environment.Environment {
		return invalid("binding_mismatch")
	}
	rendering := w.Rendering
	rendering.Viewport = imgcmp.Viewport(env.Viewport)
	rendering.Fixture = a.plan.Fixture
	rendering.DPR = env.DPR
	rendering.Renderer.Version = env.Browser.Version
	rendering.Renderer.Locale, rendering.Renderer.Timezone, rendering.Renderer.Theme = env.Locale, env.Timezone, env.Theme
	if env.Isolation == "host_browser" {
		rendering.Renderer.Platform, rendering.Renderer.Architecture = runtime.GOOS, runtime.GOARCH
	}
	result, err := imgcmp.CompareReference(ctx, w.ReferenceRoot, ref, frame.PNG, rendering)
	if errors.Is(err, imgcmp.ErrUnavailable) {
		return gap("missing_reference")
	}
	if err != nil {
		return gap("environment_error")
	}
	if result.Status == imgcmp.Invalid {
		return invalid("incompatible_reference")
	}
	out := outcome{result: "satisfied", expected: "approved PNG"}
	if result.Status == imgcmp.Mismatch {
		out.result, out.code = "violated", "product_mismatch"
	}
	out.facts.Reference = ref.Digest
	out.facts.DiffPixels = &result.DiffPixels
	out.facts.DiffRatio = result.DiffRatio
	if w.ReleaseSyntheticFrames {
		out.images = &evidence.Images{Frame: frame.PNG, Diff: result.DiffPNG}
	}
	return out
}

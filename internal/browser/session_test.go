package browser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/imgcmp"
)

// Each recorded exchange supplies the events preceding the reply. IDs are
// bound at replay time, so Fetch decisions can interleave with navigation.
type exchange struct {
	method, result string
	events         []string
}

func reply(method, result string) exchange { return exchange{method: method, result: result} }

type replay struct {
	steps  []exchange
	writes []message
	in     chan []byte
	done   chan struct{}
}

func (r *replay) Read() ([]byte, error) {
	select {
	case data := <-r.in:
		return data, nil
	case <-r.done:
		return nil, io.EOF
	}
}

func (r *replay) Write(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var m message
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	r.writes = append(r.writes, m)
	if len(r.steps) == 0 || r.steps[0].method != m.Method {
		return fmt.Errorf("unexpected command %s at %d", m.Method, len(r.writes))
	}
	if len(r.writes) > 4 && m.SessionID != "page" {
		return errors.New("command sent outside page session")
	}
	step := r.steps[0]
	r.steps = r.steps[1:]
	for _, event := range step.events {
		r.in <- []byte(event)
	}
	response, err := json.Marshal(message{ID: m.ID, SessionID: m.SessionID, Result: json.RawMessage(step.result)})
	if err != nil {
		return err
	}
	r.in <- response
	return nil
}

func (r *replay) Close() error { close(r.done); return nil }

func openReplay(t *testing.T, steps ...exchange) (*Session, *replay) {
	t.Helper()
	init := []exchange{
		reply("Browser.getVersion", `{"product":"Chromium/123"}`),
		reply("Target.createBrowserContext", `{"browserContextId":"clean"}`),
		reply("Target.createTarget", `{"targetId":"target"}`),
		reply("Target.attachToTarget", `{"sessionId":"page"}`),
		reply("Page.enable", "{}"), reply("Page.setLifecycleEventsEnabled", "{}"),
		reply("Network.enable", "{}"), reply("Network.setBypassServiceWorker", "{}"), reply("Fetch.enable", "{}"),
		reply("Emulation.setDeviceMetricsOverride", "{}"), reply("Emulation.setLocaleOverride", "{}"),
		reply("Emulation.setTimezoneOverride", "{}"), reply("Emulation.setEmulatedMedia", "{}"),
	}
	r := &replay{steps: append(init, steps...), in: make(chan []byte, 32), done: make(chan struct{})}
	s, err := newSession(t.Context(), r, Config{Chrome: "recorded", Origin: "http://stand.test", Viewport: Viewport{390, 844}}, "double")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		if len(r.steps) > 0 {
			t.Errorf("unconsumed command %s", r.steps[0].method)
		}
	})
	return s, r
}

func navigate() exchange {
	return exchange{"Page.navigate", `{"frameId":"top","loaderId":"current"}`, []string{
		`{"sessionId":"page","method":"Page.lifecycleEvent","params":{"name":"load","frameId":"top","loaderId":"blank"}}`,
		`{"sessionId":"page","method":"Page.lifecycleEvent","params":{"name":"load","frameId":"top","loaderId":"current"}}`,
	}}
}

var world = reply("Page.createIsolatedWorld", `{"executionContextId":9}`)

func TestT23_HostBrowserOptIn(t *testing.T) {
	t.Setenv("TASKCHECK_ALLOW_HOST_BROWSER", "")
	if _, err := OpenHostForTest(t.Context(), Config{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unexpected launch: %v", err)
	}
	t.Setenv("TASKCHECK_CHROME", "/missing/Chrome")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := FindChrome(executable); err != nil || got != executable {
		t.Fatalf("explicit path: %q %v", got, err)
	}
	if _, err := FindChrome(""); !errors.Is(err, ErrLaunch) {
		t.Fatalf("untrusted fallback: %v", err)
	}
}

func TestT70_OriginAndNetworkLog(t *testing.T) {
	nav := navigate()
	nav.events = append([]string{
		`{"sessionId":"page","method":"Network.requestWillBeSent","params":{"requestId":"n","request":{"method":"GET","url":"http://stand.test/?token=secret"}}}`,
		`{"sessionId":"page","method":"Fetch.requestPaused","params":{"networkId":"n","requestId":"a","request":{"method":"GET","url":"http://stand.test:80/"}}}`,
		`{"sessionId":"page","method":"Network.responseReceived","params":{"requestId":"n","response":{"status":200}}}`,
		`{"sessionId":"page","method":"Network.requestWillBeSent","params":{"requestId":"r","request":{"method":"POST","url":"http://stand.test/redirect"}}}`,
		`{"sessionId":"page","method":"Network.requestWillBeSent","params":{"requestId":"r","redirectResponse":{"status":303},"request":{"method":"GET","url":"http://stand.test:81/out"}}}`,
		`{"sessionId":"page","method":"Fetch.requestPaused","params":{"networkId":"r","requestId":"b","request":{"method":"GET","url":"http://stand.test:81/out"}}}`,
	}, nav.events...)
	s, r := openReplay(t, nav, reply("Fetch.continueRequest", "{}"), reply("Fetch.failRequest", "{}"), world)
	ctx := t.Context()
	for _, bad := range []string{"https://stand.test/", "http://stand.test.evil/", "http://stand.test@evil/", "file:///abc", "http://stand.test:81/"} {
		if s.Navigate(ctx, bad) == nil {
			t.Fatalf("allowed %s", bad)
		}
	}
	if err := s.Navigate(ctx, "http://stand.test/"); err != nil {
		t.Fatal(err)
	}
	log := s.Requests()
	if len(log) != 3 || log[0].URL != "http://stand.test/" || log[0].Status != 200 || log[1].Method != "POST" || log[1].Status != 303 || !log[2].Blocked || log[2].Status != 0 {
		t.Fatalf("requests: %+v", log)
	}
	env := log[0].Environment
	if env.Isolation != "double" || env.Execution != "replay" || env.Locale != "ru-RU" || env.Timezone != "UTC" || env.DPR != 1 || env.Browser.Version != "Chromium/123" {
		t.Fatalf("environment: %+v", env)
	}
	for _, w := range r.writes {
		switch w.Method {
		case "Target.createTarget":
			if !bytes.Contains(w.Params, []byte(`"browserContextId":"clean"`)) {
				t.Fatal("wrong browser context")
			}
		case "Emulation.setDeviceMetricsOverride":
			if string(w.Params) != `{"deviceScaleFactor":1,"height":844,"mobile":false,"width":390}` {
				t.Fatalf("viewport: %s", w.Params)
			}
		case "Fetch.failRequest":
			if string(w.Params) != `{"errorReason":"BlockedByClient","requestId":"b"}` {
				t.Fatalf("block: %s", w.Params)
			}
		}
	}
}

var button = reply("Accessibility.getFullAXTree", `{"nodes":[{"role":{"value":"button"},"name":{"value":"Применить"},"backendDOMNodeId":7}]}`)

func measurement(width int) []exchange {
	return []exchange{
		reply("DOM.getBoxModel", `{"model":{"border":[10,20,110,20,110,60,10,60]}}`),
		reply("DOM.resolveNode", `{"object":{"objectId":"button"}}`),
		reply("Runtime.callFunctionOn", fmt.Sprintf(`{"result":{"value":{"scroll_width":%d,"client_width":98,"text_overflow":"ellipsis"}}}`, width)),
	}
}

func TestT70_ClippingAndHitTest(t *testing.T) {
	for _, obstructed := range []bool{true, false} {
		t.Run(fmt.Sprint(obstructed), func(t *testing.T) {
			steps := []exchange{navigate(), world, button}
			steps = append(steps, measurement(150)...)
			steps = append(steps, measurement(98)...)
			steps = append(steps, reply("DOM.getNodeForLocation", `{"backendNodeId":11}`),
				reply("DOM.resolveNode", `{"object":{"objectId":"button"}}`), reply("DOM.resolveNode", `{"object":{"objectId":"hit"}}`),
				reply("Runtime.callFunctionOn", fmt.Sprintf(`{"result":{"value":%t}}`, !obstructed)))
			if !obstructed {
				steps = append(steps, reply("Input.dispatchMouseEvent", "{}"), reply("Input.dispatchMouseEvent", "{}"))
			}
			s, r := openReplay(t, steps...)
			ctx := t.Context()
			if err := s.Navigate(ctx, "http://stand.test/"); err != nil {
				t.Fatal(err)
			}
			el, err := s.ByRole(ctx, "button", "Применить")
			if err != nil {
				t.Fatal(err)
			}
			g, err := s.Measure(ctx, el)
			if err != nil || !g.TextClipped || g.Bounds != (Rect{10, 20, 100, 40}) || g.Environment != el.Environment {
				t.Fatalf("geometry: %+v %v", g, err)
			}
			err = s.Click(ctx, el)
			if obstructed && !errors.Is(err, ErrObstructed) || !obstructed && err != nil {
				t.Fatalf("hit test: %v", err)
			}
			var clicks []string
			for _, w := range r.writes {
				if w.Method == "Input.dispatchMouseEvent" {
					var p struct {
						X, Y int
						Type string
					}
					if err := json.Unmarshal(w.Params, &p); err != nil || p.X != 60 || p.Y != 40 {
						t.Fatalf("coordinates: %s", w.Params)
					}
					clicks = append(clicks, p.Type)
				}
			}
			if obstructed && len(clicks) != 0 || !obstructed && strings.Join(clicks, ",") != "mousePressed,mouseReleased" {
				t.Fatalf("clicks: %v", clicks)
			}
		})
	}
}

func TestT70_PipeFraming(t *testing.T) {
	scan := bufio.NewScanner(strings.NewReader("{}\x00{\"id\":2}\x00truncated"))
	scan.Split(splitMessage)
	if !scan.Scan() || scan.Text() != "{}" || !scan.Scan() || scan.Text() != `{"id":2}` || scan.Scan() || scan.Err() == nil {
		t.Fatal("bad NUL framing")
	}
}

func capture(t *testing.T, c color.Color) exchange {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, c)
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return reply("Page.captureScreenshot", fmt.Sprintf(`{"data":"%s"}`, base64.StdEncoding.EncodeToString(data.Bytes())))
}

func TestT72_VisualMatchIndependentOfList(t *testing.T) {
	first := capture(t, color.Black)
	stable := capture(t, color.White)
	// Independent, opaque white reference for the synthetic panel.
	var expected bytes.Buffer
	panel := image.NewGray(image.Rect(0, 0, 2, 2))
	for i := range panel.Pix {
		panel.Pix[i] = 255
	}
	if err := png.Encode(&expected, panel); err != nil {
		t.Fatal(err)
	}
	steps := []exchange{navigate(), world, reply("Runtime.evaluate", `{"result":{"value":true}}`), first, stable, stable,
		reply("DOM.getDocument", `{"root":{"nodeId":1}}`), reply("DOM.querySelectorAll", `{"nodeIds":[2]}`), reply("DOM.describeNode", `{"node":{"backendNodeId":6}}`),
		reply("DOM.focus", "{}"), reply("Input.insertText", "{}"), button}
	steps = append(steps, measurement(98)...)
	s, r := openReplay(t, append(steps,
		reply("DOM.getNodeForLocation", `{"backendNodeId":7}`),
		reply("Input.dispatchMouseEvent", "{}"), reply("Input.dispatchMouseEvent", "{}"),
		reply("Accessibility.getFullAXTree", `{"nodes":[{"role":{"value":"link"},"name":{"value":"Недоступный курс"},"backendDOMNodeId":8}]}`))...)
	ctx := t.Context()
	if err := s.Navigate(ctx, "http://stand.test/"); err != nil {
		t.Fatal(err)
	}
	frame, err := s.Capture(ctx, Rect{10, 20, 2, 2})
	if err != nil || frame.Environment != s.Environment() || imgcmp.ComparePNG(expected.Bytes(), frame.PNG, imgcmp.Options{}).Status != imgcmp.Match {
		t.Fatalf("visual match: %v", err)
	}
	el, err := s.ByCSS(ctx, "#filter")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertText(ctx, el, "Только доступные"); err != nil {
		t.Fatal(err)
	}
	apply, err := s.ByRole(ctx, "button", "Применить")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Click(ctx, apply); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByRole(ctx, "link", "Недоступный курс"); err != nil {
		t.Fatal(err)
	}
	for _, w := range r.writes {
		if w.Method == "Page.captureScreenshot" && !bytes.Contains(w.Params, []byte(`"clip":{"height":2,"scale":1,"width":2,"x":10,"y":20}`)) {
			t.Fatalf("clip: %s", w.Params)
		}
	}
}

func TestT23_AmbiguousLocators(t *testing.T) {
	s, _ := openReplay(t, navigate(), world,
		reply("Accessibility.getFullAXTree", `{"nodes":[
			{"role":{"value":"button"},"name":{"value":"Open"},"backendDOMNodeId":1},
			{"role":{"value":"button"},"name":{"value":"Open"},"backendDOMNodeId":2}]}`),
		reply("DOM.getDocument", `{"root":{"nodeId":1}}`), reply("DOM.querySelectorAll", `{"nodeIds":[2,3]}`))
	ctx := t.Context()
	if err := s.Navigate(ctx, "http://stand.test/"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ByRole(ctx, "button", "Open"); !errors.Is(err, ErrSelector) {
		t.Fatalf("role: %v", err)
	}
	if _, err := s.ByCSS(ctx, "button"); !errors.Is(err, ErrSelector) {
		t.Fatalf("CSS: %v", err)
	}
}

func TestT71_UnstableFrameKeepsGeometry(t *testing.T) {
	a := capture(t, color.Black)
	b := capture(t, color.White)
	steps := []exchange{navigate(), world, button, reply("Runtime.evaluate", `{"result":{"value":true}}`)}
	for range 5 {
		steps = append(steps, a, b)
	}
	s, _ := openReplay(t, append(steps, measurement(98)...)...)
	ctx := t.Context()
	if err := s.Navigate(ctx, "http://stand.test/"); err != nil {
		t.Fatal(err)
	}
	el, err := s.ByRole(ctx, "button", "Применить")
	if err != nil {
		t.Fatal(err)
	}
	if shot, err := s.Capture(ctx, Rect{0, 0, 2, 2}); !errors.Is(err, ErrUnstable) || len(shot.PNG) != 0 {
		t.Fatalf("unstable frame: %v", err)
	}
	g, err := s.Measure(ctx, el)
	if err != nil || g.TextClipped || g.Bounds.Width != 100 {
		t.Fatalf("geometry: %+v %v", g, err)
	}
}

func TestT70_PipeWrite(t *testing.T) {
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer out.Close()
	p := pipe{out: out}
	if err := p.Write(t.Context(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(in)
	if err != nil || string(data) != "{}\x00" {
		t.Fatalf("pipe: %q %v", data, err)
	}
}

//go:build browser

package browser

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

const repeatLive = "TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags browser -count=1 -v ./internal/browser -run TestT70_HostChrome"

func localServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	// httptest.NewServer panics if the sandbox denies loopback listeners.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback unavailable: %v; retry: %s", err, repeatLive)
	}
	s := &httptest.Server{Listener: ln, Config: &http.Server{Handler: h}}
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func TestT70_HostChrome(t *testing.T) {
	if os.Getenv("TASKCHECK_ALLOW_HOST_BROWSER") != "1" {
		t.Skipf("host browser disabled; retry: %s", repeatLive)
	}
	var reached atomic.Bool
	other := localServer(t, func(w http.ResponseWriter, r *http.Request) { reached.Store(true) })
	stand := localServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="ru"><style>
		body{margin:0}button{display:block;width:240px;height:50px;font:24px sans-serif;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
		@media(max-width:400px){button{width:50px}}
		</style><button id="apply" onclick="this.textContent='Готово'">Применить</button>
		<script src="%s/blocked.js"></script></html>`, other.URL)
	})
	for _, v := range []Viewport{{390, 844}, {1440, 900}} {
		t.Run(fmt.Sprint(v.Width), func(t *testing.T) {
			ctx := t.Context()
			s, err := OpenHostForTest(ctx, Config{Origin: stand.URL, Viewport: v})
			if errors.Is(err, ErrLaunch) {
				t.Skipf("%v; retry: %s", err, repeatLive)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}()
			if err := s.Navigate(ctx, stand.URL+"/"); err != nil {
				t.Fatal(err)
			}
			frame, err := s.Capture(ctx, Rect{})
			if err != nil {
				t.Fatal(err)
			}
			env := frame.Environment
			if env.Isolation != "host_browser" || !env.IsolationDegraded || env.Browser.Binary == "" || env.Browser.Version == "" || env.Viewport != v {
				t.Fatalf("environment: %+v", env)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(frame.PNG))
			if err != nil || cfg.Width != v.Width || cfg.Height != v.Height {
				t.Fatalf("frame: %+v %v", cfg, err)
			}
			button, err := s.ByRole(ctx, "button", "Применить")
			if err != nil {
				t.Fatal(err)
			}
			css, err := s.ByCSS(ctx, "#apply")
			if err != nil || css.BackendNodeID != button.BackendNodeID {
				t.Fatalf("CSS: %+v %v", css, err)
			}
			g, err := s.Measure(ctx, button)
			if err != nil {
				t.Fatal(err)
			}
			if g.TextClipped != (v.Width == 390) || g.Bounds.Height != 50 || g.Bounds.Width != float64(map[int]int{390: 50, 1440: 240}[v.Width]) {
				t.Fatalf("geometry: %+v", g)
			}
			blocked := false
			for _, req := range s.Requests() {
				if req.URL == other.URL+"/blocked.js" && req.Blocked {
					blocked = true
				}
			}
			if !blocked || reached.Load() {
				t.Fatalf("origin check: %+v", s.Requests())
			}
			if err := s.Click(ctx, button); err != nil {
				t.Fatal(err)
			}
			if _, err := s.ByRole(ctx, "button", "Готово"); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: %dx%d, button %.0fx%.0f, clipped=%t, PNG %d bytes", g.Environment.Browser.Version, v.Width, v.Height, g.Bounds.Width, g.Bounds.Height, g.TextClipped, len(frame.PNG))
		})
	}
}

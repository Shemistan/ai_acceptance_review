package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sync"
	"time"
)

type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Config struct {
	Chrome                  string
	Origin                  string
	Viewport                Viewport
	DPR                     float64
	Locale, Timezone, Theme string
}

type Browser struct {
	Binary  string `json:"binary"`
	Version string `json:"version"`
}

type Environment struct {
	Isolation         string   `json:"isolation"`
	Execution         string   `json:"execution,omitempty"`
	IsolationDegraded bool     `json:"isolation_degraded"`
	Browser           Browser  `json:"browser"`
	Viewport          Viewport `json:"viewport"`
	DPR               float64  `json:"dpr"`
	Locale            string   `json:"locale"`
	Timezone          string   `json:"timezone"`
	Theme             string   `json:"theme"`
}

type params = map[string]any

type message struct {
	ID        int             `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Code    int
		Message string
	} `json:"error,omitempty"`
}

// Session executes one scenario sequentially. The reader continues to handle
// paused requests even while no scenario command is in flight.
type Session struct {
	transport CDPTransport
	env       Environment
	origin    *url.URL
	id        string
	world     int
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	attached  chan struct{}
	readErr   error
	writeMu   sync.Mutex
	next      int
	replies   chan message
	loads     chan load
	logMu     sync.Mutex
	requests  []Request
	active    map[string]int
}

type load struct{ FrameID, LoaderID, Name string }

func newSession(ctx context.Context, t CDPTransport, cfg Config, isolation string) (*Session, error) {
	origin, err := url.Parse(cfg.Origin)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Hostname() == "" || origin.User != nil ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" ||
		cfg.Viewport.Width <= 0 || cfg.Viewport.Height <= 0 || cfg.DPR < 0 || math.IsNaN(cfg.DPR) || math.IsInf(cfg.DPR, 0) {
		t.Close()
		return nil, errors.New("invalid origin or viewport")
	}
	if cfg.DPR == 0 {
		cfg.DPR = 1
	}
	if cfg.Locale == "" {
		cfg.Locale = "ru-RU"
	}
	if cfg.Timezone == "" {
		cfg.Timezone = "UTC"
	}
	if cfg.Theme == "" {
		cfg.Theme = "light"
	}
	if cfg.Theme != "light" && cfg.Theme != "dark" {
		t.Close()
		return nil, errors.New("invalid color scheme")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	s := &Session{
		transport: t, origin: origin, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), attached: make(chan struct{}),
		replies: make(chan message, 1), loads: make(chan load, 32), active: make(map[string]int),
		env: Environment{
			Isolation: isolation, IsolationDegraded: isolation == "host_browser",
			Browser:  Browser{Binary: cfg.Chrome},
			Viewport: cfg.Viewport, DPR: cfg.DPR, Locale: cfg.Locale, Timezone: cfg.Timezone, Theme: cfg.Theme,
		},
	}
	if isolation == "double" {
		s.env.Execution = "replay"
	}
	go func() {
		defer close(s.done)
		s.readErr = s.readLoop()
	}()
	if err := s.initialize(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) Close() error {
	s.cancel()
	err := s.transport.Close()
	<-s.done
	return err
}

func (s *Session) Environment() Environment { return s.env }

func (s *Session) initialize(ctx context.Context) error {
	var version struct{ Product string }
	if err := s.call(ctx, "Browser.getVersion", nil, &version); err != nil {
		return fmt.Errorf("%w: %w", ErrLaunch, err)
	}
	if version.Product == "" {
		return errors.New("missing browser version")
	}
	s.env.Browser.Version = version.Product
	var browser struct{ BrowserContextID string }
	if err := s.call(ctx, "Target.createBrowserContext", params{"disposeOnDetach": true}, &browser); err != nil {
		return err
	}
	if browser.BrowserContextID == "" {
		return errors.New("missing browser context")
	}
	var page struct{ TargetID string }
	if err := s.call(ctx, "Target.createTarget", params{"url": "about:blank", "browserContextId": browser.BrowserContextID}, &page); err != nil {
		return err
	}
	if page.TargetID == "" {
		return errors.New("missing page target")
	}
	var attached struct{ SessionID string }
	if err := s.call(ctx, "Target.attachToTarget", params{"targetId": page.TargetID, "flatten": true}, &attached); err != nil {
		return err
	}
	if attached.SessionID == "" {
		return errors.New("missing page session")
	}
	s.id = attached.SessionID
	close(s.attached)
	e := s.env
	for _, step := range []struct {
		method string
		args   params
	}{
		{"Page.enable", nil},
		{"Page.setLifecycleEventsEnabled", params{"enabled": true}},
		{"Network.enable", nil},
		{"Network.setBypassServiceWorker", params{"bypass": true}},
		{"Fetch.enable", params{"patterns": []params{{"urlPattern": "*", "requestStage": "Request"}}}},
		{"Emulation.setDeviceMetricsOverride", params{"width": e.Viewport.Width, "height": e.Viewport.Height, "deviceScaleFactor": e.DPR, "mobile": false}},
		{"Emulation.setLocaleOverride", params{"locale": e.Locale}},
		{"Emulation.setTimezoneOverride", params{"timezoneId": e.Timezone}},
		{"Emulation.setEmulatedMedia", params{"media": "screen", "features": []params{{"name": "prefers-color-scheme", "value": e.Theme}, {"name": "prefers-reduced-motion", "value": "reduce"}}}},
	} {
		if err := s.call(ctx, step.method, step.args, nil); err != nil {
			return err
		}
	}
	return nil
}

// Even IDs are scenario commands. Odd IDs are asynchronous Fetch decisions,
// whose replies must never be mistaken for the result of a scenario command.
func (s *Session) send(ctx context.Context, session, method string, args params, async bool) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.next += 2
	id := s.next
	if async {
		id++
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return 0, err
	}
	if args == nil {
		raw = nil
	}
	data, err := json.Marshal(message{ID: id, SessionID: session, Method: method, Params: raw})
	if err != nil {
		return 0, err
	}
	return id, s.transport.Write(ctx, data)
}

func (s *Session) call(ctx context.Context, method string, args params, out any) error {
	timeout := 5 * time.Second
	if method == "Page.navigate" {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	select {
	case <-s.done:
		return s.readErr
	default:
	}
	id, err := s.send(ctx, s.id, method, args, false)
	if err != nil {
		return err
	}
	for {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			return s.readErr
		case reply := <-s.replies:
			if reply.ID != id {
				continue // late response after a timeout
			}
			if reply.SessionID != s.id {
				return errors.New("unexpected CDP session")
			}
			if reply.Error != nil {
				return fmt.Errorf("%s: CDP %d: %s", method, reply.Error.Code, reply.Error.Message)
			}
			if len(reply.Result) == 0 || reply.Result[0] != '{' {
				return errors.New("missing CDP result")
			}
			if out != nil {
				return json.Unmarshal(reply.Result, out)
			}
			return nil
		}
	}
}

func (s *Session) readLoop() error {
	for {
		data, err := s.transport.Read()
		if err != nil {
			return err
		}
		var m message
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		switch {
		case m.ID == 0:
			if err := s.event(m); err != nil {
				return err
			}
		case m.ID%2 != 0:
			if m.Error != nil {
				return fmt.Errorf("Fetch interception failed: %d", m.Error.Code)
			}
		default:
			select {
			case s.replies <- m:
			case <-s.ctx.Done():
				return s.ctx.Err()
			}
		}
	}
}

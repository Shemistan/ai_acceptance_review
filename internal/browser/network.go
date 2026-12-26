package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

type Request struct {
	Environment Environment `json:"environment"`
	Method      string      `json:"method"`
	URL         string      `json:"url"`
	Status      int         `json:"status,omitempty"`
	Blocked     bool        `json:"blocked,omitempty"`
}

func (s *Session) Requests() []Request {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return append([]Request(nil), s.requests...)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func (s *Session) allowed(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && u.Scheme == s.origin.Scheme &&
		strings.EqualFold(u.Hostname(), s.origin.Hostname()) && port(u) == port(s.origin)
}

func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "[redacted]"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String()
}

type networkEvent struct {
	RequestID, NetworkID       string
	Request                    struct{ URL, Method string }
	Response, RedirectResponse struct{ Status int }
}

func (s *Session) event(m message) error {
	select {
	case <-s.attached:
		if m.SessionID != s.id {
			return nil
		}
	default:
		return nil
	}
	switch m.Method {
	case "Page.lifecycleEvent":
		var l load
		if err := json.Unmarshal(m.Params, &l); err != nil {
			return err
		}
		if l.Name == "load" {
			select {
			case s.loads <- l:
			default:
				return errors.New("too many load events")
			}
		}
		return nil
	case "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFailed", "Network.loadingFinished", "Fetch.requestPaused":
	default:
		return nil
	}
	var ev networkEvent
	if err := json.Unmarshal(m.Params, &ev); err != nil {
		return err
	}
	if ev.RequestID == "" {
		return errors.New("missing CDP request id")
	}
	blocked := m.Method == "Fetch.requestPaused" && !s.allowed(ev.Request.URL)
	s.record(m.Method, ev, blocked)
	if m.Method != "Fetch.requestPaused" {
		return nil
	}
	method, args := "Fetch.continueRequest", params{"requestId": ev.RequestID}
	if blocked {
		method = "Fetch.failRequest"
		args["errorReason"] = "BlockedByClient"
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	_, err := s.send(ctx, m.SessionID, method, args, true)
	return err
}

func (s *Session) record(method string, ev networkEvent, blocked bool) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	i, ok := s.active[ev.RequestID]
	switch method {
	case "Network.requestWillBeSent":
		if ok {
			s.requests[i].Status = ev.RedirectResponse.Status
		}
		s.active[ev.RequestID] = len(s.requests)
		s.requests = append(s.requests, Request{Environment: s.env, Method: ev.Request.Method, URL: safeURL(ev.Request.URL)})
	case "Network.responseReceived":
		if ok {
			s.requests[i].Status = ev.Response.Status
		}
	case "Network.loadingFinished", "Network.loadingFailed":
		delete(s.active, ev.RequestID)
	case "Fetch.requestPaused":
		if blocked {
			if idx, found := s.active[ev.NetworkID]; found {
				s.requests[idx].Blocked = true
			} else {
				s.requests = append(s.requests, Request{Environment: s.env, Method: ev.Request.Method, URL: safeURL(ev.Request.URL), Blocked: true})
			}
		}
	}
}

// Navigate waits for the load event of this navigation, ignoring initial
// about:blank and subframe events (including events preceding the reply).
func (s *Session) Navigate(ctx context.Context, raw string) error {
	if !s.allowed(raw) {
		return errors.New("policy_denied: URL outside stand origin")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s.world = 0
	var nav struct{ FrameID, LoaderID, ErrorText string }
	if err := s.call(ctx, "Page.navigate", params{"url": raw}, &nav); err != nil {
		return err
	}
	if nav.ErrorText != "" || nav.FrameID == "" || nav.LoaderID == "" {
		return errors.New("navigation did not load a document: " + nav.ErrorText)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.done:
			return s.readErr
		case l := <-s.loads:
			if l.LoaderID == nav.LoaderID && l.FrameID == nav.FrameID {
				return s.createWorld(ctx, nav.FrameID)
			}
		}
	}
}

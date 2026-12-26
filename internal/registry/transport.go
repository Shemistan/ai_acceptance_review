package registry

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Shemistan/taskcheck/internal/browser"
	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
)

// Transport is part of the owner's signed-off service, never a planner input.
// Only synthetic session material belongs here.
type Transport struct {
	Roles      map[string]Identity `json:"identities"`
	Fixtures   *Fixtures           `json:"fixtures,omitempty"`
	Operations map[string]Binding  `json:"operations,omitempty"`
	Web        *Web                `json:"web,omitempty"`
	Writes     bool                `json:"allow_writes,omitempty"`
}
type Identity struct {
	Header         http.Header     `json:"headers,omitempty"`
	Login          string          `json:"login,omitempty"`
	LoginField     string          `json:"login_field,omitempty"`
	Cookie         string          `json:"cookie,omitempty"`
	Path           string          `json:"path,omitempty"`
	RolePointer    string          `json:"role_pointer,omitempty"`
	SubjectPointer string          `json:"subject_pointer,omitempty"`
	Flags          map[string]bool `json:"flags,omitempty"`
	Anonymous      bool            `json:"anonymous,omitempty"`
}
type Fixtures struct {
	Header http.Header `json:"headers"`
	ID     string      `json:"id"`
	Owner  string      `json:"owner"`
}
type Binding struct {
	Delimiter      rune              `json:"delimiter,omitempty"`
	RowKey         string            `json:"row_key,omitempty"`
	VerifyRole     string            `json:"verify_role,omitempty"`
	VerifyPath     string            `json:"verify_path,omitempty"`
	IDPointer      string            `json:"id_pointer,omitempty"`
	ValuePointer   string            `json:"value_pointer,omitempty"`
	FixtureValue   string            `json:"fixture_value,omitempty"`
	ActorPointer   string            `json:"actor_pointer,omitempty"`
	Fields         map[string]string `json:"fields,omitempty"`
	AttemptPointer string            `json:"attempt_pointer,omitempty"`
	AttemptHeader  string            `json:"attempt_header,omitempty"`
	FinalPointer   string            `json:"final_pointer,omitempty"`
	AttemptState   string            `json:"attempt_state,omitempty"`
	Column         map[string]string `json:"column,omitempty"`
	Unpaged        bool              `json:"unpaged,omitempty"`
}
type Web struct {
	Ready      string                      `json:"ready"`
	Assets     []string                    `json:"assets"`
	Operations map[string]WebAction        `json:"operations"`
	Viewports  map[string]browser.Viewport `json:"viewports"`
}
type WebAction struct {
	Kind      string       `json:"kind"`
	CSS       string       `json:"css,omitempty"`
	Role      string       `json:"role,omitempty"`
	Name      string       `json:"name,omitempty"`
	Clip      browser.Rect `json:"clip,omitzero"`
	Attribute string       `json:"attribute,omitempty"`
	IDs       []string     `json:"ids,omitempty"`
}

func Settings(c config.Config) string {
	// Auto can only execute approved recipes in the same sandbox.
	if c.Checks.Mode == "auto" {
		c.Checks.Mode = "sandbox"
	}
	return domain.Digest([]any{c.Checks, c.Privacy.Exclude, c.PolicyID})
}

func (t Transport) validate(s Service) error {
	for role, v := range t.Roles {
		if s.Roles[role] == "" || !v.Anonymous && !safePath(v.Path) || v.Login != "" && !safePath(v.Login) {
			return errors.New("transport.identities: unknown role or unsafe path")
		}
		for key, values := range v.Header {
			if !validID.MatchString(key) || strings.ContainsAny(strings.Join(values, ""), "\r\n") {
				return errors.New("transport.identities: unsafe header")
			}
		}
	}
	for _, b := range t.Operations {
		if b.VerifyPath != "" && (!safePath(b.VerifyPath) || s.Roles[b.VerifyRole] == "") {
			return errors.New("transport.operations: verification binding")
		}
	}
	if t.Web != nil {
		for _, path := range t.Web.Assets {
			if !safePath(path) {
				return errors.New("transport.web.assets: unsafe path")
			}
		}
	}
	return nil
}

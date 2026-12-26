package jira

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/source"
)

const ticket = `{"key":"APP-312","fields":{"updated":"v7","description":{"type":"doc","content":[{"type":"table","content":[{"text":"CSV"}]}]},"customfield_12":"hide email","unselected":"private"}}`
const comment = `{"id":"42","body":"clarification","updated":"v2"}`

type transport struct {
	attempts  []string
	responses []string
	status    int
}

func (tr *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.attempts = append(tr.attempts, req.Method+" "+req.URL.String())
	if req.Body != nil || len(req.Header) != 1 || req.Header.Get("Accept") != "application/json" || len(tr.responses) == 0 {
		return nil, errors.New("unexpected request")
	}
	data := tr.responses[0]
	tr.responses = tr.responses[1:]
	return &http.Response{StatusCode: tr.status, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func reader(tr *transport) (Reader, config.Privacy) {
	return Reader{ID: "tracker", Origin: "https://jira.invalid", Transport: tr, Fields: []string{"customfield_12"}, Comments: []string{"42"}},
		config.Privacy{Network: "allowlist", Models: "local_only", RemoteSources: []string{"tracker"}}
}

func TestT66_JiraSelectedReads(t *testing.T) {
	tr := &transport{status: 200, responses: []string{ticket, comment, strings.Replace(ticket, "private", "ignored", 1), comment}}
	r, p := reader(tr)
	issue, err := r.Load(t.Context(), p, "APP-312", "")
	if err != nil {
		t.Fatal(err)
	}
	const path = "GET https://jira.invalid/rest/api/3/issue/APP-312"
	const get = path + "?fields=description%2Ccustomfield_12%2Cupdated"
	if !slices.Equal(tr.attempts, []string{get, path + "/comment/42", get, path + "/comment/42"}) {
		t.Fatal(tr.attempts)
	}
	if len(issue.Fields) != 3 || issue.Fields[1].Document.Text != "hide email" || issue.Fields[2].Version != "v2" ||
		issue.Fields[2].Document.Text != "clarification" || issue.Fields[0].Version != "v7" ||
		!strings.Contains(issue.Fields[0].Document.Text, `"content":[{"content":[{"text":"CSV"}],"type":"table"}]`) {
		t.Fatal(issue)
	}
	for _, f := range issue.Fields {
		if f.Document.Digest != source.Hash(f.Document.Text) || f.Document.Purpose != "target" || f.Document.ID != issue.ID+":"+f.ID {
			t.Fatal(f)
		}
	}
	raw, _ := json.Marshal(issue)
	if strings.Contains(string(raw), "hide email") || strings.Contains(string(raw), "private") {
		t.Fatal("raw data in metadata")
	}
	tr.attempts = nil
	p.Network = "offline"
	if _, err = r.Load(t.Context(), p, "APP-312", ""); err == nil {
		t.Fatal("offline allowed")
	}
	p.Network = "allowlist"
	p.RemoteSources = nil
	if _, err = r.Load(t.Context(), p, "APP-312", ""); err == nil || len(tr.attempts) != 0 {
		t.Fatal(err, tr.attempts)
	}
}

func TestT25_JiraBinding(t *testing.T) {
	for _, tc := range []struct{ name, first, second, reply, pin, want string }{
		{"missing", strings.Replace(ticket, `"hide email"`, "null", 1), ticket, comment, "", "customfield_12"},
		{"changed data", ticket, strings.Replace(ticket, "hide", "show", 1), comment, "", "digest"},
		{"changed type", strings.Replace(ticket, "hide email", "42", 1), strings.Replace(ticket, `"hide email"`, "42", 1), comment, "", "digest"},
		{"changed version", ticket, strings.Replace(ticket, "v7", "v8", 1), comment, "", "digest"},
		{"changed comment", ticket, ticket, strings.Replace(comment, "clarification", "other", 1), "", "digest"},
		{"pin", ticket, ticket, comment, source.Hash("other"), "digest"},
		{"wrong ticket", strings.Replace(ticket, "312", "313", 1), ticket, comment, "", "wrong issue"},
		{"duplicate key", strings.Replace(ticket, `"updated":`, `"updated":"v1","updated":`, 1), ticket, comment, "", "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &transport{status: 200, responses: []string{tc.first, comment, tc.second, tc.reply}}
			r, p := reader(tr)
			issue, err := r.Load(t.Context(), p, "APP-312", tc.pin)
			if err == nil || !strings.Contains(err.Error(), "jira:tracker:APP-312") || !strings.Contains(err.Error(), tc.want) ||
				tc.want == "digest" && !errors.Is(err, ErrChanged) || len(issue.Fields) != 0 {
				t.Fatal(issue, err)
			}
		})
	}
}

func TestT66_JiraNoRedirect(t *testing.T) {
	tr := &transport{status: 302, responses: []string{"private diagnostic"}}
	r, p := reader(tr)
	if _, err := r.Load(t.Context(), p, "APP-312", ""); err == nil || strings.Contains(err.Error(), "private") || len(tr.attempts) != 1 {
		t.Fatal(err, tr.attempts)
	}
	for _, key := range []string{"APP-312/../../x", "APP-312?fields=all", "https://other.invalid"} {
		if _, err := r.Load(t.Context(), p, key, ""); err == nil || len(tr.attempts) != 1 {
			t.Fatal(err, tr.attempts)
		}
	}
}

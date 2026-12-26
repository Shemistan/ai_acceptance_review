// Package jira reads selected Jira Cloud v3 fields over a trusted transport.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/source"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// Reader is owner configuration. RoundTrip makes one request, without
// following redirects. Authentication belongs to the configured transport.
type Reader struct {
	ID        string
	Origin    string
	Fields    []string
	Comments  []string
	Transport http.RoundTripper
}

type Field struct {
	ID       string          `json:"field_id"`
	Version  string          `json:"version"`
	Format   string          `json:"format"`
	Document source.Document `json:"document"`
}

type Issue struct {
	ID     string  `json:"id"`
	Fields []Field `json:"fields"`
	Digest string  `json:"digest"`
}

var (
	ErrChanged     = errors.New("source_changed")
	keyPattern     = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-[1-9][0-9]*$`)
	fieldPattern   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	commentPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// Load compares two independent projections, including field versions. A
// nonempty pin is the expected Issue.Digest from a trusted prior selection.
func (r Reader) Load(ctx context.Context, p config.Privacy, key, pin string) (Issue, error) {
	if !keyPattern.MatchString(key) || len(key) > 128 {
		return Issue{}, fmt.Errorf("jira:%s: invalid key", r.ID)
	}
	id := "jira:" + r.ID + ":" + key
	if p.Network != "allowlist" || r.ID == "" || !slices.Contains(p.RemoteSources, r.ID) {
		return Issue{}, fmt.Errorf("%s: remote read denied", id)
	}
	u, err := url.Parse(r.Origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return Issue{}, fmt.Errorf("%s: invalid origin", id)
	}
	if r.Transport == nil {
		return Issue{}, fmt.Errorf("%s: unsupported transport", id)
	}
	fields := append([]string{"description"}, r.Fields...)
	seen := map[string]bool{"updated": true, "comment": true}
	for _, f := range fields {
		if !fieldPattern.MatchString(f) || seen[f] {
			return Issue{}, fmt.Errorf("%s: invalid field selection", id)
		}
		seen[f] = true
	}
	for _, c := range r.Comments {
		if !commentPattern.MatchString(c) || seen[c] {
			return Issue{}, fmt.Errorf("%s: invalid comment selection", id)
		}
		seen[c] = true
	}
	endpoint := "https://" + u.Host + "/rest/api/3/issue/" + key
	var first Issue
	for i := range 2 {
		got, err := r.read(ctx, endpoint, id, key, fields)
		if err != nil {
			return Issue{}, fmt.Errorf("%s: %w", id, err)
		}
		if pin != "" && got.Digest != pin || i == 1 && got.Digest != first.Digest {
			return Issue{}, fmt.Errorf("%s: %w (digest mismatch)", id, ErrChanged)
		}
		first = got
	}
	return first, nil
}

type object = map[string]json.RawMessage

func (r Reader) get(ctx context.Context, endpoint string, remaining *int64) (object, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid request")
	}
	req.Header.Set("Accept", "application/json")
	res, err := r.Transport.RoundTrip(req)
	if err != nil || res == nil || res.Body == nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("transport unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, *remaining+1))
	*remaining -= int64(len(data))
	var body object
	if err != nil || *remaining < 0 || schemas.Decode(data, &body) != nil {
		return nil, errors.New("invalid or oversized response")
	}
	return body, nil
}

func str(v json.RawMessage) string {
	var s string
	json.Unmarshal(v, &s)
	return s
}

// Preserve nested ADF, including list and table order, as canonical JSON.
// Plain text is kept verbatim for byte-addressed quotes.
func (issue *Issue) add(id, version string, raw json.RawMessage) error {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if strings.TrimSpace(version) == "" || d.Decode(&v) != nil || v == nil {
		return fmt.Errorf("%s: field or version unavailable", id)
	}
	text, plain := v.(string)
	format := "text"
	if !plain {
		format = "json"
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("%s: invalid field", id)
		}
		text = string(b)
	}
	if strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
		return fmt.Errorf("%s: empty or invalid field", id)
	}
	doc := source.Document{ID: issue.ID + ":" + id, Purpose: "target", Authority: "unknown",
		Text: text, Digest: source.Hash(text)}
	issue.Fields = append(issue.Fields, Field{id, version, format, doc})
	return nil
}

func (r Reader) read(ctx context.Context, endpoint, id, key string, fields []string) (Issue, error) {
	remaining := int64(config.MaxBytes)
	body, err := r.get(ctx, endpoint+"?fields="+url.QueryEscape(strings.Join(fields, ",")+",updated"), &remaining)
	if err != nil {
		return Issue{}, err
	}
	var values object
	if str(body["key"]) != key || json.Unmarshal(body["fields"], &values) != nil {
		return Issue{}, errors.New("wrong issue or missing fields")
	}
	issue := Issue{ID: id}
	for _, f := range fields {
		if err := issue.add(f, str(values["updated"]), values[f]); err != nil {
			return Issue{}, err
		}
	}
	for _, c := range r.Comments {
		comment, err := r.get(ctx, endpoint+"/comment/"+c, &remaining)
		if err != nil {
			return Issue{}, fmt.Errorf("comment %s: %w", c, err)
		}
		if str(comment["id"]) != c {
			return Issue{}, fmt.Errorf("comment %s: wrong ID", c)
		}
		if err := issue.add("comment:"+c, str(comment["updated"]), comment["body"]); err != nil {
			return Issue{}, err
		}
	}
	raw, err := json.Marshal(issue.Fields)
	if err != nil {
		return Issue{}, err
	}
	issue.Digest = source.Hash("jira-v1\n" + string(raw))
	return issue, nil
}

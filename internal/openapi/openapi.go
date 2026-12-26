// Package openapi reads contract data exclusively from an in-memory snapshot.
package openapi

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Parameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
	Type     string `json:"type"`
	Format   string `json:"format,omitempty"`
}
type Content struct {
	Status string `json:"status,omitempty"`
	Media  string `json:"media,omitempty"`
	Type   string `json:"type,omitempty"`
	Format string `json:"format,omitempty"`
}
type Operation struct {
	ID           string                `json:"operation_id"`
	Original     string                `json:"original_id,omitempty"`
	Method       string                `json:"method"`
	Path         string                `json:"path"`
	Pointer      string                `json:"pointer"`
	Parameters   []Parameter           `json:"parameters,omitempty"`
	Body         []Content             `json:"body,omitempty"`
	BodyRequired bool                  `json:"body_required,omitempty"`
	Responses    []Content             `json:"responses,omitempty"`
	Security     []map[string][]string `json:"security"`
}
type Result struct {
	Operations []Operation
	Gaps       []string
}

func LocalID(service, method, route string) string {
	return fmt.Sprintf("op-%x", sha256.Sum256([]byte(service+"\x00"+method+"\x00"+route)))[:27]
}

type object = map[string]any

func obj(v any) object       { o, _ := v.(object); return o }
func list(v any) []any       { a, _ := v.([]any); return a }
func str(v any) string       { s, _ := v.(string); return s }
func boolean(v any) bool     { b, _ := v.(bool); return b }
func escape(s string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(s) }

type reader struct {
	files     map[string][]byte
	docs      map[string]any
	remaining int
	gaps      map[string]bool
}

func (r *reader) load(name string) (any, error) {
	if doc, ok := r.docs[name]; ok {
		return doc, nil
	}
	data, ok := r.files[name]
	if !ok || !fs.ValidPath(name) || len(data) > 1<<20 || len(r.docs) >= 64 {
		return nil, errors.New("missing or oversized document")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	var n yaml.Node
	if d.Decode(&n) != nil || len(n.Content) != 1 || d.Decode(new(yaml.Node)) != io.EOF {
		return nil, errors.New("invalid OpenAPI document")
	}
	doc, err := decode(n.Content[0], 0)
	if err == nil {
		r.docs[name] = doc
	}
	return doc, err
}

// Preserve unquoted numeric response keys, rejecting aliases and duplicate keys.
func decode(n *yaml.Node, depth int) (any, error) {
	if depth > 48 || n.Anchor != "" {
		return nil, errors.New("unsupported YAML nesting or anchor")
	}
	switch n.Kind {
	case yaml.MappingNode:
		m := object{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if _, ok := m[k.Value]; ok || k.Kind != yaml.ScalarNode || k.Value == "<<" {
				return nil, errors.New("invalid or duplicate key")
			}
			v, err := decode(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			m[k.Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		a := []any{}
		for _, item := range n.Content {
			v, err := decode(item, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		return a, nil
	case yaml.ScalarNode:
		if n.ShortTag() == "!!bool" {
			return strings.EqualFold(n.Value, "true"), nil
		}
		return n.Value, nil
	}
	return nil, errors.New("unsupported YAML node")
}

func (r *reader) target(file, ref string) (string, any, error) {
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "" || u.Host != "" || u.RawQuery != "" || strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, `\`) {
		return "", nil, errors.New("external $ref unsupported")
	}
	if u.Path != "" {
		file = path.Join(path.Dir(file), u.Path)
	}
	v, err := r.load(file)
	if err != nil {
		return "", nil, err
	}
	if u.Fragment != "" {
		if !strings.HasPrefix(u.Fragment, "/") {
			return "", nil, errors.New("unsupported $ref anchor")
		}
		for _, part := range strings.Split(u.Fragment[1:], "/") {
			if strings.Contains(strings.NewReplacer("~0", "", "~1", "").Replace(part), "~") {
				return "", nil, errors.New("invalid $ref escape")
			}
			k := strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
			if a, ok := v.([]any); ok {
				i, e := strconv.Atoi(k)
				if e != nil || i < 0 || i >= len(a) || strconv.Itoa(i) != k {
					return "", nil, errors.New("invalid $ref index")
				}
				v = a[i]
			} else {
				v = obj(v)[k]
			}
			if v == nil {
				return "", nil, errors.New("unresolved $ref")
			}
		}
	}
	return file, v, nil
}

// Expand with a traversal budget, not just a depth bound (a DAG may fan out).
func (r *reader) expand(file, ptr string, v any, depth int, active map[string]bool) any {
	r.remaining--
	if depth > 48 || r.remaining < 0 || len(ptr) > 4096 {
		r.gaps[file+": $ref expansion limit"] = true
		return nil
	}
	switch x := v.(type) {
	case object:
		if ref, ok := x["$ref"]; ok {
			key := file + "#" + str(ref)
			if active[key] {
				r.gaps[file+ptr+": cyclic $ref"] = true
				return nil
			}
			name, to, err := r.target(file, str(ref))
			if err != nil || str(ref) == "" {
				reason := "empty $ref"
				if err != nil {
					reason = err.Error()
				}
				r.gaps[file+ptr+": "+reason] = true
				return nil
			}
			active[key] = true
			out := r.expand(name, ptr, to, depth+1, active)
			delete(active, key)
			return out
		}
		out := object{}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if r.remaining < 0 {
				break
			}
			if k == "servers" {
				continue
			}
			out[k] = r.expand(file, ptr+"/"+escape(k), x[k], depth+1, active)
		}
		return out
	case []any:
		var out []any
		for i, y := range x {
			if r.remaining < 0 {
				break
			}
			out = append(out, r.expand(file, fmt.Sprintf("%s/%d", ptr, i), y, depth+1, active))
		}
		return out
	}
	return v
}

func schemaType(s object) string {
	t := str(s["type"])
	if t == "array" {
		return "array<" + str(obj(s["items"])["type"]) + ">"
	}
	if t == "" && s["properties"] != nil {
		return "object"
	}
	return t
}
func content(m object, status string) []Content {
	c := obj(m["content"])
	var result []Content
	for _, media := range slices.Sorted(maps.Keys(c)) {
		s := obj(obj(c[media])["schema"])
		result = append(result, Content{status, media, schemaType(s), str(s["format"])})
	}
	if len(result) == 0 && status != "" {
		result = append(result, Content{Status: status})
	}
	return result
}

var version = regexp.MustCompile(`^3\.[0-9]+\.[0-9]+([-+].*)?$`)
var validID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

func Parse(service, name string, files map[string][]byte) (Result, error) {
	r := reader{files: files, docs: map[string]any{}, remaining: 100000, gaps: map[string]bool{}}
	doc, err := r.load(name)
	if err != nil {
		return Result{}, err
	}
	root := obj(doc)
	if !version.MatchString(str(root["openapi"])) || obj(root["paths"]) == nil {
		return Result{}, errors.New("unsupported OpenAPI version or paths")
	}
	paths := obj(r.expand(name, "#/paths", root["paths"], 0, map[string]bool{}))
	// Inventory unresolved links also in definitions not reached by an operation.
	if components := root["components"]; components != nil {
		r.expand(name, "#/components", components, 0, map[string]bool{})
	}
	counts := map[string]int{}
	result := Result{}
	for _, route := range slices.Sorted(maps.Keys(paths)) {
		item := obj(paths[route])
		ptr := "#/paths/" + escape(route)
		if !strings.HasPrefix(route, "/") || item == nil {
			r.gaps[name+ptr+": unsupported path"] = true
			continue
		}
		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			m := obj(item[method])
			if m == nil {
				continue
			}
			op := Operation{Method: strings.ToUpper(method), Path: route, Pointer: ptr + "/" + method, Original: str(m["operationId"])}
			params := map[string]Parameter{}
			for _, group := range []any{item["parameters"], m["parameters"]} {
				for _, entry := range list(group) {
					p := obj(entry)
					s := obj(p["schema"])
					param := Parameter{str(p["name"]), str(p["in"]), boolean(p["required"]), schemaType(s), str(s["format"])}
					if param.Name == "" || param.Type == "" {
						r.gaps[name+op.Pointer+": unresolved parameter"] = true
						continue
					}
					params[param.In+"/"+param.Name] = param
				}
			}
			for _, k := range slices.Sorted(maps.Keys(params)) {
				op.Parameters = append(op.Parameters, params[k])
			}
			body := obj(m["requestBody"])
			op.Body = content(body, "")
			op.BodyRequired = boolean(body["required"])
			resp := obj(m["responses"])
			for _, status := range slices.Sorted(maps.Keys(resp)) {
				op.Responses = append(op.Responses, content(obj(resp[status]), status)...)
			}
			for _, part := range slices.Concat(op.Body, op.Responses) {
				if part.Media != "" && (part.Type == "" || part.Type == "array<>") {
					r.gaps[name+op.Pointer+": unsupported content schema"] = true
				}
			}
			sec, ok := m["security"]
			if !ok {
				sec = root["security"]
			}
			op.Security = []map[string][]string{}
			for _, entry := range list(sec) {
				schemes := map[string][]string{}
				for k, val := range obj(entry) {
					schemes[k] = []string{}
					for _, scope := range list(val) {
						schemes[k] = append(schemes[k], str(scope))
					}
				}
				op.Security = append(op.Security, schemes)
			}
			counts[op.Original]++
			result.Operations = append(result.Operations, op)
		}
	}
	for i, op := range result.Operations {
		id := op.Original
		if !validID.MatchString(id) || counts[id] != 1 {
			if id != "" {
				r.gaps[name+op.Pointer+": ambiguous or invalid operationId"] = true
			}
			id = LocalID(service, op.Method, op.Path)
		}
		result.Operations[i].ID = id
	}
	result.Gaps = slices.Sorted(maps.Keys(r.gaps))
	return result, nil
}

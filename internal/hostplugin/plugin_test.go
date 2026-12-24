package hostplugin

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/schemas/v1"
	"gopkg.in/yaml.v3"
)

// Decode into native YAML types so e.g. the string "false" cannot enable
// implicit invocation. The expected maps below also enforce exact field names.
func metadata(raw string) (map[string]any, error) {
	dec := yaml.NewDecoder(strings.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if dec.Decode(new(yaml.Node)) != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	var check func(*yaml.Node) error
	check = func(n *yaml.Node) error {
		if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Tag == "!!merge" || n.Style&yaml.TaggedStyle != 0 {
			return errors.New("ambiguous YAML metadata")
		}
		for _, child := range n.Content {
			if err := check(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := check(&doc); err != nil {
		return nil, err
	}
	var v map[string]any
	err := doc.Decode(&v)
	return v, err
}

func TestT15_PluginMetadata(t *testing.T) {
	for _, bad := range []string{"name: a\nname: b", "name: &anchor a\nother: *anchor", "name: a\n---\nname: b", "name: !!str a"} {
		if _, err := metadata(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	for _, bad := range []string{`{"name":"a","name":"b"}`, `{} {}`} {
		if schemas.Decode([]byte(bad), new(any)) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func checkManifest(t *testing.T, root string, claude bool) {
	t.Helper()
	path := root + "/plugin.json"
	if claude {
		path = root + "/.claude-plugin/plugin.json"
	}
	var m map[string]string
	if err := schemas.Decode([]byte(read(t, path)), &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"name": "taskcheck", "version": "0.1.0", "description": m["description"]}
	if !claude {
		want["$schema"] = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	}
	if strings.TrimSpace(m["description"]) == "" || !reflect.DeepEqual(m, want) {
		t.Fatal(m)
	}
	if claude {
		return
	}
	var market map[string]any
	if err := schemas.Decode([]byte(read(t, root+"/.agents/plugins/marketplace.json")), &market); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{
		"name":   m["name"],
		"source": map[string]any{"source": "local", "path": "./"},
		"policy": map[string]any{"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
	}
	if !reflect.DeepEqual(market, map[string]any{"name": "taskcheck-local", "plugins": []any{entry}}) {
		t.Fatal(market)
	}
}

func checkSkill(t *testing.T, dir, action string, claude bool) {
	t.Helper()
	raw, ok := strings.CutPrefix(read(t, dir+"/SKILL.md"), "---\n")
	head, body, end := strings.Cut(raw, "\n---\n")
	if !ok || !end {
		t.Fatal("missing front matter", dir)
	}
	fields, err := metadata(head)
	if err != nil {
		t.Fatal(err)
	}
	desc, _ := fields["description"].(string)
	want := map[string]any{"name": action, "description": desc, "disable-model-invocation": true}
	if !claude {
		agents, err := metadata(read(t, dir+"/agents/openai.yaml"))
		if err != nil || !reflect.DeepEqual(agents, map[string]any{"policy": map[string]any{"allow_implicit_invocation": false}}) {
			t.Fatalf("%s: %v %v", dir, agents, err)
		}
	}
	if strings.TrimSpace(desc) == "" || !reflect.DeepEqual(fields, want) {
		t.Fatal(dir, fields)
	}
	required := []string{"scripts/host.sh", "TASKCHECK_INSIDE_RUN", "TASKCHECK_CHILD", "local_only", "host-summary", "Не меняй вердикт"}
	if action == "plan" || action == "review" || action == "taskcheck" {
		required = append(required, "setup_required", "setup PRESET", "stdin", "pair", "delegate", "BASE", "HEAD")
		if claude {
			required = append(required, "AskUserQuestion")
		} else {
			required = append(required, "в чате")
		}
	}
	if action == "plan" || action == "review" || action == "taskcheck" || action == "recheck" {
		required = append(required, "status --request-id KEY")
	}
	if strings.Contains(body, "prepare ") || strings.Contains(body, "Не проси текст задачи") {
		t.Fatal(dir, "outdated manual workflow")
	}
	for _, s := range required {
		if !strings.Contains(body, s) {
			t.Fatalf("%s: missing %q", dir, s)
		}
	}
}

func TestT15_Plugins(t *testing.T) {
	// Only this subset of §3.1 is exposed to the host.
	actions := []string{"review", "plan", "status", "report", "setup", "recheck"}
	command := regexp.MustCompile("\x60taskcheck ([^\x60\\s]+)")
	personal := regexp.MustCompile(`(?i)(/users/|/home/|[a-z]:[\\/]users[\\/]|~/|github_pat_|AKIA[0-9A-Z]{16})`)
	const base = "../../plugins/"
	for _, host := range []string{"claude", "codex"} {
		t.Run(host, func(t *testing.T) {
			root := base + host + "/taskcheck"
			checkManifest(t, root, host == "claude")
			if host == "codex" {
				checkSkill(t, root+"/skills/taskcheck", "taskcheck", false)
			}
			for _, a := range actions {
				checkSkill(t, root+"/skills/"+a, a, host == "claude")
			}
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				if !d.Type().IsRegular() {
					t.Fatalf("not packaged locally: %s", path)
				}
				data := read(t, path)
				if personal.MatchString(data) || policy.Sensitive(data) {
					t.Fatalf("private data in %s", path)
				}
				for _, match := range command.FindAllStringSubmatch(data, -1) {
					if !slices.Contains(actions, match[1]) {
						t.Fatalf("%s: unknown command %q", path, match[1])
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	if read(t, base+"claude/taskcheck/scripts/host.sh") != read(t, base+"codex/taskcheck/scripts/host.sh") {
		t.Fatal("host scripts diverged")
	}
}

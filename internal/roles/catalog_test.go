package roles_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/roles"
)

func load(t *testing.T, opt roles.Options) *roles.Catalog {
	t.Helper()
	c, err := roles.Load(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func kafka(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../testdata/roles/kafka-delivery.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func options() roles.Options {
	return roles.Options{Checks: map[string][]string{"sre": {"kafka-duplicate", "kafka-restart", "queue-depth"}}}
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func hash(raw string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }

func child(id, parent string) string {
	return "---\nversion: 1\nid: " + id + "\ntitle: Специалист\nextends: " + parent + "\n---\nПроверь " + id + "."
}

func TestT19_Kafka(t *testing.T) {
	c := load(t, options())
	raw := kafka(t)
	r, err := c.Specialize([]byte(raw), "Повтор после остановки")
	if err != nil || r.Hash != hash(raw) || r.Reason == "" || r.Parent != "sre" || r.Instructions == "" || r.ContextBytes != 64000 ||
		!slices.Equal(r.Capabilities, []string{"text"}) || !slices.Equal(r.Checks, []string{"kafka-duplicate", "kafka-restart"}) {
		t.Fatal(r, err)
	}
	r.Checks[0] = "admin"
	alias := strings.ReplaceAll(raw, "kafka-delivery", "another-name")
	alias = strings.Replace(alias, "kafka-duplicate, kafka-restart", "kafka-restart, kafka-duplicate", 1)
	merged, err := c.Specialize([]byte(alias), "Повтор")
	if err != nil || merged.ID != r.ID || merged.Checks[0] != "kafka-duplicate" {
		t.Fatal(merged, err)
	}
	second, err := c.Specialize([]byte(child("offset", r.ID)), "Смещение")
	if err != nil || second.ContextBytes != 64000 || !slices.Equal(second.Checks, merged.Checks) {
		t.Fatal(second, err)
	}
	if _, err := c.Specialize([]byte(child("third", "sre")), "Третий"); !errors.Is(err, roles.ErrLimit) {
		t.Fatal(err)
	}
	if _, ok := load(t, options()).Lookup(r.ID); ok {
		t.Fatal("temporary role persisted")
	}
	opt := options()
	zero := 0
	opt.MaxTemporary = &zero
	if _, err := load(t, opt).Specialize([]byte(raw), "Вопрос"); !errors.Is(err, roles.ErrLimit) {
		t.Fatal(err)
	}
}

func TestT19_StrictRole(t *testing.T) {
	c := load(t, options())
	raw := kafka(t)
	for _, bad := range []string{"binary: /bin/sh", "command: run", "endpoint: http://127.0.0.1", "secret: KEY", "api_key_env: KEY", "version: 1", "stage: M3", "competencies: [authz]", "extra: true"} {
		if _, err := c.Specialize([]byte(strings.Replace(raw, "version: 1", "version: 1\n"+bad, 1)), "Риск"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, pair := range [][2]string{
		{"version: 1", "version: 2"}, {"kafka-delivery", "../bad"}, {"kafka-delivery", "planner"}, {"kafka-delivery", "sre"},
		{"extends: sre", "extends: unknown"}, {"[text]", "[text, shell]"}, {"64000", "96001"}, {"64000", "0"},
		{"kafka-duplicate", "unauthorized"}, {"kafka-duplicate", "kafka-restart"}, {"signals: [kafka, consumer, offset, retry]", "signals: &s [kafka]"},
		{"title: Доставка событий Kafka", "title: ' '"}, {"---\nversion", "version"},
	} {
		if _, err := c.Specialize([]byte(strings.Replace(raw, pair[0], pair[1], 1)), "Риск"); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	for _, data := range []string{raw + strings.Repeat("a", roles.MaxFileBytes), raw + "\x00", raw + "password=synthetic", strings.Split(raw, "Проследи")[0]} {
		if _, err := c.Specialize([]byte(data), "Риск"); err == nil {
			t.Error("accepted invalid body")
		}
	}
	opt := options()
	opt.Checks["sre"] = []string{"../bad"}
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("invalid check inherited from root")
	}
	opt = options()
	opt.AllowedParents = []string{}
	if _, err := load(t, opt).Specialize([]byte(raw), "Риск"); err == nil {
		t.Fatal("denied parent")
	}
}

func TestT19_ProjectApproval(t *testing.T) {
	opt := options()
	opt.UserDir = t.TempDir()
	opt.Project = t.TempDir()
	dir := filepath.Join(opt.Project, ".taskcheck", "roles")
	write(t, opt.UserDir, "kafka.md", kafka(t))
	raw := child("restart", "kafka-delivery")
	write(t, dir, "restart.md", raw)
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("unapproved project role")
	}
	opt.ApprovedProject = map[string]string{"restart": hash(raw)}
	r, ok := load(t, opt).Lookup("restart")
	if !ok || r.ContextBytes != 64000 || len(r.Checks) != 2 {
		t.Fatal(r)
	}
	write(t, dir, "restart.md", raw+"!")
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("changed role")
	}
	replacement := child("kafka-delivery", "sre")
	write(t, dir, "restart.md", replacement)
	opt.ApprovedProject = map[string]string{"kafka-delivery": hash(replacement)}
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("silent replacement")
	}
	opt.Replacements = opt.ApprovedProject
	if replaced, _ := load(t, opt).Lookup("kafka-delivery"); replaced.Hash != hash(replacement) {
		t.Fatal(replaced)
	}
	opt.UserDir = dir
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("user trust inside project")
	}
}

func TestT19_GraphAndFiles(t *testing.T) {
	opt := options()
	opt.UserDir = t.TempDir()
	write(t, opt.UserDir, "a.md", child("first", "last"))
	write(t, opt.UserDir, "z.md", child("last", "first"))
	if _, err := roles.Load(t.Context(), opt); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal(err)
	}
	write(t, opt.UserDir, "z.md", child("last", "sre"))
	if r, _ := load(t, opt).Lookup("first"); len(r.Checks) != 3 {
		t.Fatal(r)
	}
	write(t, opt.UserDir, "z.md", child("sre", "dba"))
	if _, err := roles.Load(t.Context(), opt); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatal(err)
	}
	opt.UserDir = t.TempDir()
	if err := os.Symlink("../../bad", filepath.Join(opt.UserDir, "bad.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := roles.Load(t.Context(), opt); err == nil {
		t.Fatal("symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := roles.Load(ctx, opt); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestT86_Catalog(t *testing.T) {
	c := load(t, roles.Options{})
	if len(c.IDs()) != 16 {
		t.Fatal(c.IDs())
	}
	m3 := 0
	for _, id := range c.IDs() {
		r, ok := c.Lookup(id)
		if !ok || id != r.ID || r.Version != 1 || len(r.Competencies) == 0 || r.Question == "" || r.Evidence == "" || r.Instructions == "" {
			t.Fatal(r)
		}
		if r.Stage == "M3" {
			m3++
		}
	}
	if m3 != 9 {
		t.Fatal(m3)
	}
	for _, tc := range []struct{ topic, competency, id string }{
		{"mobile_client", "mobile", "mobile-developer"}, {"CI", "ci", "devops-engineer"},
		{"migration", "migration", "dba"}, {"documentation", "documentation", "technical-writer"},
		{"client_logic", "client_logic", "frontend-developer"},
	} {
		got, err := c.Select(tc.topic, []string{"native"})
		if err != nil || got.Competency != tc.competency || !slices.Equal(got.Roles, []string{tc.id}) {
			t.Fatal(got, err)
		}
	}
	if _, err := c.Select("driver.sql", nil); !errors.Is(err, roles.ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestT86_NativeAndRestrictions(t *testing.T) {
	c := load(t, options())
	r, err := c.Specialize([]byte(child("android-permissions", "mobile-developer")), "Отказ в разрешении")
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Select("android", []string{"browser", "screenshot"})
	if !errors.Is(err, roles.ErrUnsupported) || got.RequiredExecutor != "native" || !slices.Contains(got.Roles, r.ID) {
		t.Fatal(got, err)
	}
	narrow := strings.Replace(child("limited", "sre"), "extends: sre", "extends: sre\ncheck_ids: []\ncapabilities: []\nmax_context_bytes: 100", 1)
	r, err = c.Specialize([]byte(narrow), "Ограничение")
	if err != nil || len(r.Checks) != 0 || len(r.Capabilities) != 0 || r.ContextBytes != 100 {
		t.Fatal(r, err)
	}
	for _, field := range []string{"capabilities: [text]", "check_ids: [queue-depth]", "max_context_bytes: 101"} {
		raw := strings.Replace(child("expand", "limited"), "extends: limited", "extends: limited\n"+field, 1)
		if _, err := c.Specialize([]byte(raw), "Вопрос"); err == nil || errors.Is(err, roles.ErrLimit) {
			t.Fatal(field, err)
		}
	}
}

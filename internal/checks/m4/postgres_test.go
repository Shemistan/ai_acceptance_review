package m4

import (
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

func migration(image string) Migration {
	return Migration{Image: image, From: "v1", To: "v2", Reversible: true,
		Seed: "CREATE TABLE items(id integer); INSERT INTO items VALUES (1)",
		Up:   "UPDATE items SET id=2; ALTER TABLE items ADD CONSTRAINT positive CHECK (id>0)",
		Down: "ALTER TABLE items DROP CONSTRAINT positive; UPDATE items SET id=1",
		Read: "SELECT id FROM items", Before: 1, After: 2,
		Constraint: "SELECT EXISTS (SELECT FROM pg_constraint WHERE conrelid='items'::regclass AND conname='positive' AND convalidated)",
		Explain:    "SELECT id FROM items WHERE id=2"}
}

func TestT22_PostgreSQL(t *testing.T) {
	for _, tc := range []struct{ name, rows, status, reason string }{
		{"ok", "1\n2\nt\n1", "satisfied", ""},
		{"migration", "1\n3\nt\n1", "violated", "product_mismatch"},
		{"constraint", "1\n2\nf\n1", "violated", "product_mismatch"},
		{"rollback", "1\n2\nt\n2", "violated", "product_mismatch"},
		{"no rollback", "1\n2\nt", "satisfied", ""},
		{"fixture", "0\n2\nt\n1", "invalid", "fixture_error"},
		{"missing image", "", "not_verified", "unsupported"},
		{"wrong build", "", "invalid", "binding_mismatch"},
		{"adapter exit", "", "not_verified", "environment_error"},
		{"empty read", "", "invalid", "contract_drift"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, target, e := setup(t)
			p := migration(digest([]byte("postgres:16")))
			if tc.name == "no rollback" {
				p.Down, p.Reversible = "", false
			}
			target.Units[target.Unit] = evidence.Unit{Revision: target.Revision, Digest: p.Digest()}
			if tc.name == "wrong build" {
				p.Up = "SELECT 0"
			}
			e.missing = tc.name == "missing image"
			e.run = func(s sandbox.ContainerSpec) (string, int, error) {
				if s.NetworkMode != "internal" || s.NetworkID != strings.Repeat("a", 64) || s.Image != p.Image ||
					s.Args[2] != pgScript || s.Args[5] != p.Read || s.Args[6] != p.Up || s.Args[9] != p.Down {
					t.Fatal(s)
				}
				if tc.name == "adapter exit" {
					return "", 2, nil
				}
				return "160004\n" + tc.rows + "\n" + `[{"Plan":{"Node Type":"Seq Scan","Relation Name":"private","Actual Rows":1}}]`, 0, nil
			}
			result := r.PostgreSQL(t.Context(), target, p)
			check(t, result, tc.status, tc.reason)
			if e.missing || tc.name == "wrong build" {
				if len(e.specs) != 0 || e.networks != 0 || e.images != 0 {
					t.Fatal("unexpected provisioning")
				}
			} else if e.networks != 1 || e.reaps != 1 || e.images != 0 {
				t.Fatal("job lifecycle")
			}
			if result.Observation.Confirmed {
				d := details[DatabaseReport](t, r, result)
				if d.Plan.Node != "Seq Scan" || d.ServerVersion != 160004 || (d.Restored != nil) != p.Reversible {
					t.Fatal(d)
				}
			}
		})
	}
}

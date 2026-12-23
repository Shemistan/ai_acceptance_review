package m4

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
)

// Migration pins the candidate SQL separately from owner-supplied fixture,
// state (one integer), constraint (one boolean) and EXPLAIN queries.
type Migration struct {
	Image, From, To                           string
	Seed, Up, Down, Read, Constraint, Explain string
	Before, After                             int64
	Reversible                                bool
}

func (p Migration) Digest() string {
	return "sha256:" + domain.Digest([]string{p.Up, p.Down})
}

type QueryPlan struct {
	Node   string      `json:"Node Type"`
	Rows   int64       `json:"Actual Rows"`
	TimeMS float64     `json:"Actual Total Time"`
	Plans  []QueryPlan `json:"Plans,omitempty"`
}

type DatabaseReport struct {
	From, To, Dataset string
	ServerVersion     int
	Before, After     int64
	Constraint        bool
	Restored          *int64
	Plan              QueryPlan
	Elapsed           time.Duration
}

// SQL is never interpolated into shell source. Each -c opens an independent
// session as a non-superuser, including all state reads. No TCP listener.
const pgScript = `set -eu
export PGDATA=/tmp/cluster PGHOST=/tmp PGDATABASE=postgres
initdb -U admin --no-locale -A trust --no-sync >/dev/null
pg_ctl -l /tmp/server.log -o "-c listen_addresses= -k /tmp -c shared_buffers=16MB -c max_connections=12" -w start >/dev/null
trap 'pg_ctl -m immediate -w stop >/dev/null' EXIT
psql -XqAt -v ON_ERROR_STOP=1 -U admin -c 'CREATE ROLE app LOGIN; CREATE SCHEMA AUTHORIZATION app; ALTER ROLE app SET search_path=app' >/dev/null
sql() { psql -XqAt -v ON_ERROR_STOP=1 -U app -c "$1"; }
read_only() { PGOPTIONS='-c default_transaction_read_only=on' sql "$1"; }
sql 'SHOW server_version_num'
sql "$1" >/dev/null
read_only "$2"
sql "$3" >/dev/null
read_only "$2"
read_only "$4"
if [ "$6" != "" ]; then
  read_only "EXPLAIN (ANALYZE, FORMAT JSON) $5" >/tmp/plan
  sql "$6" >/dev/null
  read_only "$2"
  cat /tmp/plan
else
  read_only "EXPLAIN (ANALYZE, FORMAT JSON) $5"
fi`

var planNode = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 ]{0,63}$`)

func (q QueryPlan) valid(depth int) bool {
	if depth > 32 || !planNode.MatchString(q.Node) || q.Rows < 0 || q.TimeMS < 0 {
		return false
	}
	for _, p := range q.Plans {
		if !p.valid(depth + 1) {
			return false
		}
	}
	return true
}

func (p Migration) parse(raw []byte, d *DatabaseReport) bool {
	n := 4
	if p.Reversible {
		n++
	}
	parts := bytes.SplitN(raw, []byte("\n"), n+1)
	if len(parts) != n+1 {
		return false
	}
	v, err := strconv.Atoi(string(parts[0]))
	if err != nil || v/10000 != 16 {
		return false
	}
	d.ServerVersion = v
	if d.Before, err = strconv.ParseInt(string(parts[1]), 10, 64); err != nil {
		return false
	}
	if d.After, err = strconv.ParseInt(string(parts[2]), 10, 64); err != nil {
		return false
	}
	if string(parts[3]) != "t" && string(parts[3]) != "f" {
		return false
	}
	d.Constraint = string(parts[3]) == "t"
	if p.Reversible {
		restored, err := strconv.ParseInt(string(parts[4]), 10, 64)
		if err != nil {
			return false
		}
		d.Restored = &restored
	}
	var plans []struct{ Plan QueryPlan }
	if json.Unmarshal(parts[n], &plans) != nil || len(plans) != 1 || !plans[0].Plan.valid(0) {
		return false
	}
	d.Plan = plans[0].Plan
	return true
}

func (r Runner) PostgreSQL(ctx context.Context, t Target, p Migration) Result {
	return r.run(ctx, t, "postgres_migration", "state, constraints and declared rollback", func(ctx context.Context, j *job) {
		if p.Digest() != t.Units[t.Unit].Digest || !identifier.MatchString(p.From) || !identifier.MatchString(p.To) || p.From == p.To ||
			p.Reversible != (p.Down != "") || len(t.Units) != 1 {
			j.fail("invalid", "binding_mismatch")
			return
		}
		for _, sql := range []string{p.Seed, p.Read, p.Up, p.Constraint, p.Explain, p.Down} {
			if len(sql) > 64<<10 || strings.ContainsAny(sql, "\x00\\") || policy.Sensitive(sql) || sql != "" && strings.TrimSpace(sql) == "" {
				j.fail("invalid", "contract_drift")
				return
			}
		}
		if p.Seed == "" || p.Read == "" || p.Up == "" || p.Constraint == "" || p.Explain == "" {
			j.fail("invalid", "contract_drift")
			return
		}
		if !j.present(ctx, p.Image) {
			return
		}
		defer j.cleanup()
		network, err := r.Engine.CreateNetwork(ctx, j.labels)
		if err != nil {
			return
		}
		spec := j.spec(p.Image, "sh", "-c", pgScript, "taskcheck-pg", p.Seed, p.Read, p.Up, p.Constraint, p.Explain, p.Down)
		spec.NetworkID, spec.NetworkMode, spec.TmpfsBytes = network, "internal", 256<<20
		e := &j.record.Environment
		e.ImageDigest, e.BuildLocation, e.Toolchain = p.Image, "prebuilt", "postgres:16"
		d := DatabaseReport{From: p.From, To: p.To, Dataset: t.Fixture}
		start := r.now()
		out, _, exit, err := j.invoke(ctx, spec)
		d.Elapsed = r.now().Sub(start)
		if err != nil || exit != 0 {
			return
		}
		if len(out) > 256<<10 || !p.parse(out, &d) {
			j.fail("invalid", "contract_drift")
			return
		}
		if d.Before != p.Before {
			j.fail("invalid", "fixture_error")
			return
		}
		j.details = d
		j.record.Actual.Exit = &exit
		j.record.Actual.Flags = map[string]bool{"state": d.After == p.After, "constraint": d.Constraint}
		if p.Reversible {
			j.record.Actual.Flags["rollback"] = *d.Restored == d.Before
		}
		j.compare(d.After == p.After && d.Constraint && (!p.Reversible || *d.Restored == d.Before))
	})
}

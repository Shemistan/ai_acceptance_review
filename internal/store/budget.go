package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
)

const migration3 = `
CREATE TABLE IF NOT EXISTS ceilings(budget TEXT PRIMARY KEY, deadline INTEGER, rules BLOB);
CREATE TABLE IF NOT EXISTS debits(budget TEXT, run TEXT, job TEXT, attempt INTEGER, provider TEXT, profile TEXT, shared TEXT, upper_usd INTEGER, estimate REAL, tokens INTEGER, PRIMARY KEY(run,job,attempt));
CREATE INDEX IF NOT EXISTS by_budget ON debits(budget);
CREATE TABLE IF NOT EXISTS checkpoints(run TEXT, job TEXT, digest TEXT, PRIMARY KEY(run,job));
PRAGMA user_version=3;`

// Convert the shortest decimal representation to microdollars. Round
// reservations up and ceilings down, including sub-microdollar amounts.
func micros(cost float64, up bool) (int64, error) {
	if cost < 0 || math.IsNaN(cost) || math.IsInf(cost, 0) {
		return 0, ErrBudget
	}
	n, _ := new(big.Rat).SetString(strconv.FormatFloat(cost, 'g', -1, 64))
	n.Mul(n, big.NewRat(1000000, 1))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(n.Num(), n.Denom(), rem)
	if up && rem.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrBudget
	}
	return q.Int64(), nil
}

func (s *DB) startBudget(tx *sql.Tx, a Action) error {
	var deadline int64
	if a.Timeout > 0 {
		deadline = s.now().Add(a.Timeout).UnixNano()
	}
	raw, err := json.Marshal(a.Config)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO ceilings VALUES(?,?,?)", a.Budget, deadline, raw)
	return err
}
func (s *DB) RemainingTime(ctx context.Context, budget string, limit time.Duration) (time.Duration, error) {
	var deadline int64
	err := s.db.QueryRowContext(ctx, "SELECT deadline FROM ceilings WHERE budget=?", budget).Scan(&deadline)
	if err == sql.ErrNoRows {
		return limit, nil
	}
	if err != nil || deadline == 0 {
		return limit, err
	}
	return min(limit, time.Unix(0, deadline).Sub(s.now())), nil
}

// A debit survives an unavailable completion. An estimate is never proof
// that the provider charged less than the reserved upper bound.
func (s *DB) debit(tx *sql.Tx, budget, run string, j domain.Job) error {
	var raw []byte
	var deadline int64
	err := tx.QueryRow("SELECT deadline,rules FROM ceilings WHERE budget=?", budget).Scan(&deadline, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if deadline != 0 && s.now().UnixNano() >= deadline {
		return ErrBudget
	}
	var c config.Config
	if err = json.Unmarshal(raw, &c); err != nil {
		return err
	}
	p := c.Profiles[j.Profile]
	var calls, provider, profile, group int
	var reserved int64
	var estimated float64
	err = tx.QueryRow(`SELECT count(*),count(*) FILTER (WHERE provider=?),count(*) FILTER (WHERE profile=?),count(*) FILTER (WHERE shared=?),
 coalesce(sum(upper_usd),0),coalesce(sum(coalesce(estimate,upper_usd/1000000.0)),0) FROM debits WHERE budget=?`, p.Adapter, j.Profile, p.QuotaGroup, budget).Scan(&calls, &provider, &profile, &group, &reserved, &estimated)
	if err != nil {
		return err
	}
	over := func(limit, used int) bool { return limit > 0 && used >= limit }
	if over(c.Providers[p.Adapter], provider) || over(p.MaxCalls, profile) || p.QuotaGroup != "" && over(c.Quotas[p.QuotaGroup], group) {
		return ErrBudget
	}
	var bound *int64
	if p.CostBound != nil {
		n, err := micros(*p.CostBound, true)
		if err != nil {
			return err
		}
		bound = &n
	}
	l := c.Limits
	switch l.CostPolicy {
	case "hard":
		if bound == nil || l.MaxCost == nil {
			return ErrBudget
		}
		cap, err := micros(*l.MaxCost, false)
		if err != nil || *bound > cap-reserved {
			return ErrBudget
		}
	case "soft":
		if l.MaxCost == nil || estimated >= *l.MaxCost {
			return ErrBudget
		}
	}
	_, err = tx.Exec("INSERT INTO debits VALUES(?,?,?,?,?,?,?,?,NULL,NULL)", budget, run, j.ID, j.Attempts, p.Adapter, j.Profile, p.QuotaGroup, bound)
	return err
}

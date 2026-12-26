package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/eval"
	"github.com/Shemistan/taskcheck/internal/runner"
)

// Only the experiment accepts a choice of execution alongside --suite.
func init() { commands["eval"] += " checks" }

func evalCommand(ctx context.Context, o options, out io.Writer, proc runner.Process) (int, error) {
	if o.command != "eval" || o.has("out") || o.has("format") && o.get("format") != "json" || o.has("checks") && o.get("checks") != "sandbox" || o.has("config") && !o.has("live") {
		return 2, errors.New("unsupported: eval --suite PATH [--checks sandbox] [--live] [--format json]")
	}
	opts := eval.Options{Suite: o.get("suite"), Live: o.has("live"), Sandbox: o.has("checks"), Now: o.now}
	if opts.Live {
		profile := os.Getenv("TASKCHECK_EVAL_PROFILE")
		limit, err := strconv.Atoi(os.Getenv("TASKCHECK_EVAL_MAX_CALLS"))
		if os.Getenv("TASKCHECK_LIVE") != "1" || os.Getenv("TASKCHECK_CHILD") == "1" || profile == "" || err != nil || limit < 1 {
			return 2, errors.New("unsupported: live skipped, require TASKCHECK_LIVE=1, TASKCHECK_EVAL_PROFILE and TASKCHECK_EVAL_MAX_CALLS")
		}
		dir := filepath.Dir(filepath.Dir(opts.Suite))
		path := o.get("config")
		if path == "" {
			path = filepath.Join(config.Dir(), "config.yaml")
		}
		path, err = filepath.Abs(path)
		if err != nil || !runner.Outside(dir, path) {
			return 2, errors.New("policy_denied: untrusted eval config")
		}
		c, err := config.Load(ctx, path, true)
		if err != nil {
			return 2, err
		}
		client := models(c, dir, proc)
		for name, driver := range client.Drivers {
			client.Drivers[name] = eval.Driver{Driver: driver}
		}
		opts.Permission = &eval.Permission{Config: c, Profile: profile, MaxCalls: limit, Preview: o.diag, Provider: client}
	}
	report, err := eval.Run(ctx, opts)
	if err != nil {
		if ctx.Err() != nil {
			return 130, ctx.Err()
		}
		if errors.Is(err, eval.ErrUnavailable) {
			return 3, err
		}
		return 2, err
	}
	data, err := report.JSON()
	if err != nil {
		return 4, err
	}
	if _, err = out.Write(append(data, '\n')); err != nil {
		return 4, err
	}
	return 0, nil
}

package hostplugin

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/verdict"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

// Run the installed script in a different directory. PATH has no other tools,
// and the child never inherits a user's profile or credentials.
const double = `#!/bin/bash
if [[ -n ${TASKCHECK_DETACH-} ]]; then
    # Like the CLI: run in the background, save "code\nsummary", answer at once.
    path=$TASKCHECK_DETACH
    unset TASKCHECK_DETACH
    if [[ $MODE == bg ]]; then
        # Truly in the background, with the pid file the wrapper checks.
        ( /bin/sleep 2; out=$("$0" "$@"); printf '%s\n%s\n' "$?" "$out" > "$path.tmp" && /bin/mv "$path.tmp" "$path" ) </dev/null >/dev/null 2>&1 &
        printf '%s\n' "$!" > "${path%.result}.pid"
        while (( $# )); do [[ $1 == --request-id ]] && key=$2; shift; done
        printf '{"state":"started","request_id":"%s","exit_code":0}\n' "$key"
        exit 0
    fi
    out=$("$0" "$@")
    printf '%s\n%s\n' "$?" "$out" > "$path.tmp" && /bin/mv "$path.tmp" "$path"
    while (( $# )); do [[ $1 == --request-id ]] && key=$2; shift; done
    printf '{"state":"started","request_id":"%s","exit_code":0}\n' "$key"
    exit 0
fi
printf '%s\n' "$*" >> "$HOME/calls"
printf 'PRIVATE_ERROR\n' >&2
command=$1
key=K
while (( $# )); do
    case $1 in
        --request-id) key=$2 ;;
        --task) file=$2 ;;
    esac
    shift
done
if [[ $command == configure ]]; then
    echo '{"state":"configured","exit_code":0}'
    exit
fi
if [[ $command == status && $MODE == bg ]]; then
    exit 2 # The run has not saved its first state yet.
fi
if [[ $command != status ]]; then
    if [[ $file == - ]]; then /bin/cat > "$HOME/input"; fi
    case $MODE in
        setup) echo '{"state":"setup_required","presets":["claude","codex","pair","delegate"],"exit_code":2}'; exit 2 ;;
        login) echo "$LOGIN"; exit 3 ;;
        slow) /bin/sleep 2 ;;
        lost) exit 1 ;;
        timeout) exit 124 ;;
        leak)
            [[ $(<"$HOME/config.yaml") == *local_only* ]] || exit 3
            printf '%s\n' "$(<"$file")" 'PRIVATE_REPORT'
            exit 2 ;;
    esac
fi
printf '%s\n' "${SUMMARY/REQUEST/$key}"
exit "$CODE"
`

type host struct {
	home, script, summary, input string
	env                          []string
}

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func accepted() domain.Report {
	return domain.Report{
		Plan:    domain.Plan{ID: "P", Snapshot: "S", ReviewType: "acceptance", Simulation: true},
		Run:     domain.Run{Request: "REQUEST", RunID: "R", State: "finished", Execution: "replay"},
		Verdict: "accepted", Freshness: "current", Complete: true,
		Coverage: domain.Coverage{Applicable: 1, ByStatus: map[string]int{"passed": 1}},
		// Both clients worked: the summary carries profiles_used.
		Jobs: []domain.Job{{ID: "J1", Profile: "claude", Status: "succeeded", ModelIsolation: "client_flags"}, {ID: "J2", Profile: "codex", Status: "succeeded", ModelIsolation: "client_flags"}},
	}
}

func encode(t *testing.T, r domain.Report) string {
	t.Helper()
	b, err := json.Marshal(report.Host(r))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func eachHost(t *testing.T, test func(*testing.T, *host)) {
	t.Helper()
	for _, name := range []string{"claude", "codex"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			for _, dir := range []string{"bin", "requests", "project"} {
				if err := os.Mkdir(filepath.Join(home, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write(t, home+"/bin/taskcheck", double, 0700)
			write(t, home+"/verified", "v1 summary\n", 0600)
			write(t, home+"/config.yaml", "privacy: {models: local_only}\n", 0600)
			write(t, home+"/project/task.md", "PRIVATE_TASK", 0600)
			write(t, home+"/calls", "", 0600)
			path, err := filepath.Abs("../../plugins/" + name + "/taskcheck/scripts/host.sh")
			if err != nil {
				t.Fatal(err)
			}
			test(t, &host{home: home, script: path, summary: encode(t, accepted())})
		})
	}
}

func (h *host) call(t *testing.T, code int, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/bash", append([]string{h.script}, args...)...)
	cmd.Dir = h.home + "/project"
	cmd.Stdin = strings.NewReader(h.input)
	cmd.Env = append([]string{"HOME=" + h.home, "PATH=" + h.home + "/bin", "TASKCHECK_HOST_HOME=" + h.home, "SUMMARY=" + h.summary, "CODE=0"}, h.env...)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || diag.Len() != 0 || strings.Contains(out.String(), "PRIVATE_") || strings.Contains(out.String(), h.home) {
		t.Fatalf("%v: want exit %d, got %v, stdout %q, stderr %q", args, code, err, out.String(), diag.String())
	}
	return out.String()
}

func receipt(t *testing.T, raw string) string {
	t.Helper()
	var v report.Summary
	if err := schemas.Decode([]byte(raw), &v); err != nil || !regexp.MustCompile(`^[a-z0-9]{26}$`).MatchString(v.Request) {
		t.Fatalf("invalid receipt: %s, %v", raw, err)
	}
	return v.Request
}

func TestT63_RequestReplay(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		h.env = []string{"MODE=lost"}
		key := receipt(t, h.call(t, 0, "review", "task.md"))
		if err := os.Remove(h.home + "/project/task.md"); err != nil {
			t.Fatal(err)
		}
		if other := receipt(t, h.call(t, 0, "status")); other != key {
			t.Fatalf("lost action %s, got %s", key, other)
		}
		want := "review --task task.md --task-authority host --head HEAD --request-id " + key + " --format host-summary\n" +
			"status --request-id " + key + " --format host-summary\n"
		if got := read(t, h.home+"/calls"); got != want {
			t.Fatalf("calls %q", got)
		}
		if receipt(t, h.call(t, 0, "recheck", "R")) == key {
			t.Fatal("new action reused key")
		}
	})
}

func TestT15_HostLaunch(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		for _, env := range []string{"TASKCHECK_CHILD=1", "TASKCHECK_INSIDE_RUN=1", "TASKCHECK_INSIDE_RUN="} {
			h.env = []string{env}
			h.call(t, 2, "status", "R")
			h.call(t, 2, "review", "task.md")
			h.call(t, 2, "setup", "pair")
		}
		h.env = nil
		h.call(t, 2, "plan", "../task.md", "main", "HEAD")
		h.call(t, 2, "plan", "task.md", "$(touch marker)", "HEAD")
		h.call(t, 2, "report", "R", "--format", "md")
		h.call(t, 2, "setup", "--config", "task.md")
		h.call(t, 2, "setup", "bogus")
		h.call(t, 2, "resume", "R")
		h.env = []string{"MODE=timeout"}
		key := receipt(t, h.call(t, 0, "plan", "task.md", "main", "HEAD"))
		h.env = nil
		recheck := receipt(t, h.call(t, 0, "recheck", "R"))
		review := receipt(t, h.call(t, 0, "review", "--plan", "P"))
		h.call(t, 0, "dry-run", "./task.md", "main", "HEAD")
		h.call(t, 0, "setup", "pair")
		h.call(t, 0, "report", "R")
		h.call(t, 0, "status", "R")
		h.call(t, 0, "status", "--request-id", key)
		write(t, h.home+"/project/taskcheck", double, 0700)
		h.env = []string{"PATH=" + h.home + "/project:" + h.home + "/bin"}
		h.call(t, 3, "status", "R")
		h.env = nil
		write(t, h.home+"/verified", "v2 summary", 0600)
		h.call(t, 2, "status", "R")
		want := []string{
			"plan --explain --task task.md --task-authority host --head HEAD --base main --request-id " + key,
			"recheck R --head HEAD --request-id " + recheck,
			"review --plan P --request-id " + review,
			"plan --dry-run --task ./task.md --task-authority host --head HEAD --base main",
			"configure --preset pair --non-interactive",
			"report R", "status R", "status --request-id " + key,
		}
		const suffix = " --format host-summary\n"
		if got := read(t, h.home+"/calls"); got != strings.Join(want, suffix)+suffix {
			t.Fatal(got)
		}
	})
}

func TestT15_HostSetupAndText(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		h.env = []string{"TASKCHECK_HOST_HOME=", "MODE=setup"}
		if err := os.MkdirAll(h.home+"/.local/bin", 0700); err != nil {
			t.Fatal(err)
		}
		write(t, h.home+"/.local/bin/taskcheck", double, 0700)
		started := h.call(t, 0, "review", "task.md")
		if !strings.HasPrefix(started, `{"state":"started","request_id":"`) {
			t.Fatal(started)
		}
		if err := schemas.Validate("host_summary", []byte(started)); err != nil {
			t.Fatal(err)
		}
		if got := h.call(t, 2, "status"); !strings.Contains(got, `"presets":["claude","codex","pair","delegate"]`) {
			t.Fatal(got)
		}
		h.call(t, 0, "setup", "delegate")
		h.env = []string{"TASKCHECK_HOST_HOME="}
		h.input = "  PRIVATE_TEXT\n$(touch marker) ' $HOME  \n\n"
		h.summary = strings.Replace(h.summary, `"model_isolation":"client_flags",`, "", 1)
		h.summary = strings.Replace(h.summary, `"state":`, `"model_isolation":"owner_profile","authority":"owner_input","channel":"host_command","task_sha256":"`+strings.Repeat("a", 64)+`","state":`, 1)
		id := receipt(t, h.call(t, 0, "review", "-"))
		raw := h.call(t, 0, "status", "--request-id", id)
		if got := read(t, h.home+"/input"); got != h.input || strings.Contains(read(t, h.home+"/calls"), "PRIVATE_TEXT") || !strings.Contains(raw, "owner_profile") {
			t.Fatal("task bytes, argv or summary mismatch")
		}
		files, err := os.ReadDir(h.home + "/.local/state/taskcheck/requests")
		names := []string{}
		for _, f := range files {
			names = append(names, f.Name())
		}
		// Two runs left their results and the receipt of the last one; the
		// task text itself was never kept.
		if err != nil || len(names) != 3 || !strings.Contains(strings.Join(names, " "), id+".result") || !strings.Contains(strings.Join(names, " "), "last") {
			t.Fatal(names, err)
		}
	})
}

func TestT44_HostPrivacy(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		local := exec.CommandContext(t.Context(), h.home+"/bin/taskcheck", "review", "--task", "task.md")
		local.Dir = h.home + "/project"
		local.Env = []string{"HOME=" + h.home, "SUMMARY=" + h.summary, "CODE=0"}
		out, err := local.Output()
		var v report.Summary
		if err != nil || schemas.Decode(out, &v) != nil || !v.Simulation {
			t.Fatalf("local simulation: %q, %v", out, err)
		}
		// Positive control: the same local double can see the synthetic file.
		terminal := exec.CommandContext(t.Context(), h.home+"/bin/taskcheck", "review", "--task", "task.md")
		terminal.Dir = h.home + "/project"
		terminal.Env = []string{"HOME=" + h.home, "MODE=leak"}
		rawControl, err := terminal.CombinedOutput()
		if err == nil || string(rawControl) != "PRIVATE_ERROR\nPRIVATE_TASK\nPRIVATE_REPORT\n" {
			t.Fatalf("control: %q, %v", rawControl, err)
		}
		before := read(t, h.home+"/calls")
		write(t, h.home+"/verified", "v1 deny", 0600)
		h.call(t, 2, "review", "task.md")
		h.call(t, 2, "report", "R")
		if read(t, h.home+"/calls") != before {
			t.Fatal("contact before approval")
		}
		write(t, h.home+"/verified", "v1 summary", 0600)
		h.env = []string{"MODE=leak"}
		h.call(t, 0, "review", "task.md", "main", "HEAD")
		h.call(t, 2, "status")
		h.call(t, 2, "wait")
		if read(t, h.home+"/calls") == before {
			t.Fatal("double did not run")
		}
		h.env = nil
		raw := h.summary
		for _, bad := range []string{
			raw + "\nPRIVATE_ERROR",
			strings.Replace(raw, `"finished"`, `"PRIVATE_TASK"`, 1),
			strings.Replace(raw, "taskcheck report R", "taskcheck report PRIVATE_REPORT", 1),
			`{"text":"PRIVATE_REPORT",` + raw[1:],
			`{"simulation":false,` + raw[1:],
			strings.Replace(raw, `"simulation":true,`, "", 1),
		} {
			h.summary = bad
			h.call(t, 4, "report", "R")
		}
	})
}

func TestT64_HostExit(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		for _, tc := range []struct {
			code           int
			state, verdict string
		}{{10, "finished", "changes_requested"}, {20, "finished", "inconclusive"}, {22, "in_progress", ""}} {
			r := accepted()
			r.Exit, r.State, r.Verdict = tc.code, tc.state, tc.verdict
			r.Complete = tc.code == 10
			h.summary = encode(t, r)
			h.env = []string{"CODE=" + strconv.Itoa(tc.code)}
			id := receipt(t, h.call(t, 0, "review", "task.md", "main", "HEAD"))
			raw := h.call(t, tc.code, "wait", "--request-id", id, "5")
			r.Request = receipt(t, raw)
			var got report.Summary
			if err := schemas.Decode([]byte(raw), &got); err != nil || got != report.Host(r) {
				t.Fatalf("changed CLI result: %s, %v", raw, err)
			}
		}
	})
}

func TestT64_HostLabels(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		r := accepted()
		r.Simulation = false
		r.Execution = "real"
		if !verdict.AcceptCI(r, r.Snapshot) {
			t.Fatal("invalid positive control")
		}
		for _, simulation := range []bool{true, false} {
			r.Simulation, r.Evaluation = simulation, !simulation
			if simulation {
				r.Execution = "replay"
			} else {
				r.Execution = "real"
			}
			h.summary = encode(t, r)
			raw := h.call(t, 0, "report", "R")
			var got report.Summary
			if err := schemas.Validate("host_summary", []byte(raw)); err != nil {
				t.Fatal(err)
			}
			r.Request = "K"
			if err := schemas.Decode([]byte(raw), &got); err != nil || got != report.Host(r) || !strings.HasPrefix(raw, `{"simulation":`) || verdict.AcceptCI(r, r.Snapshot) {
				t.Fatalf("%s %v", raw, err)
			}
		}
	})
}

// A missing sign-in reaches the host as one error: the client and the exact
// command, nothing else of the CLI output.
func TestHostLoginError(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		for _, tc := range []struct{ line, want string }{
			{`{"reason":"auth_required","client":"codex","login_command":"codex login","exit_code":3}`,
				`{"state":"error","reason":"auth_required","client":"codex","login_command":"codex login","exit_code":3}` + "\n"},
			{`{"reason":"auth_required","client":"claude,codex","login_command":"claude auth login; codex login","exit_code":3}`,
				`{"state":"error","reason":"auth_required","client":"claude,codex","login_command":"claude auth login; codex login","exit_code":3}` + "\n"},
			{`{"reason":"auth_required","client":"claude","login_command":"CLAUDE_CONFIG_DIR=\"/o/cli-home/claude-code\" claude auth login","exit_code":3}`,
				`{"state":"error","reason":"auth_required","client":"claude","login_command":"CLAUDE_CONFIG_DIR=\"/o/cli-home/claude-code\" claude auth login","exit_code":3}` + "\n"},
			{`{"reason":"auth_required","client":"codex","login_command":"codex login $(PRIVATE_X)","exit_code":3}`, `{"state":"error","exit_code":3}` + "\n"},
		} {
			h.env = []string{"MODE=login", "LOGIN=" + tc.line}
			key := receipt(t, h.call(t, 0, "plan", "task.md", "main", "HEAD"))
			got := h.call(t, 3, "status", "--request-id", key)
			if got != tc.want {
				t.Fatalf("%s\nwant %s", got, tc.want)
			}
			if tc.want != `{"state":"error","exit_code":3}`+"\n" {
				if err := schemas.Validate("host_summary", []byte(got)); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

// Bash 3.2 keeps here-documents and here-strings in /tmp. A host sandbox may
// forbid writing there, and every summary would then read as incompatible.
func TestHostNoTempFiles(t *testing.T) {
	for _, name := range []string{"claude", "codex"} {
		if body := read(t, "../../plugins/"+name+"/taskcheck/scripts/host.sh"); strings.Contains(body, "<<") {
			t.Fatal(name, "host.sh uses a here-document or here-string")
		}
	}
}

// review returns before the run ends; wait returns the summary once saved.
func TestHostBackground(t *testing.T) {
	eachHost(t, func(t *testing.T, h *host) {
		h.env = []string{"MODE=slow"}
		key := receipt(t, h.call(t, 0, "review", "task.md", "main", "HEAD"))
		if receipt(t, h.call(t, 0, "wait", "--request-id", key, "30")) != key {
			t.Fatal("wait lost the request")
		}
		h.call(t, 2, "wait", "--request-id", key, "541")
		h.call(t, 2, "wait", "--request-id", "../x")
		// A real background run: before its first saved state status says
		// preparing, wait then returns the final summary.
		h.env = []string{"MODE=bg"}
		key = receipt(t, h.call(t, 0, "review", "task.md", "main", "HEAD"))
		if got := h.call(t, 0, "status", "--request-id", key); got != `{"state":"preparing","request_id":"`+key+`","exit_code":0}`+"\n" {
			t.Fatal(got)
		}
		if err := schemas.Validate("host_summary", []byte(`{"state":"preparing","request_id":"`+key+`","exit_code":0}`)); err != nil {
			t.Fatal(err)
		}
		if got := h.call(t, 0, "wait", "--request-id", key, "30"); !strings.Contains(got, `"verdict":"accepted"`) || receipt(t, got) != key {
			t.Fatal(got)
		}
	})
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// testVersion is the version the tests' init requires thresh at: the one the
// go command gives a module a replace directive provides.
const testVersion = "v0.0.0-00010101000000-000000000000"

// replaceGoMod writes dir/.thresh/go.mod as a module that replaces thresh by
// this source tree, so a test's init needs no network, and its hooks run the
// thresh under test.
func replaceGoMod(t *testing.T, dir string) {
	t.Helper()
	src, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	writeTest(t, filepath.Join(dir, ".thresh", "go.mod"),
		"module thresh\n\ngo 1.27.0\n\nreplace github.com/sdboyer/thresh => "+src+"\n")
}

// graph is the outcome of resolving thresh's module graph, which happens once.
var graph = sync.OnceValue(func() error {
	cmd := exec.Command("go", "list", "-m", "all")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go list -m all: %v\n%s", err, out)
	}
	return nil
})

// offline keeps the go command in a test from the network and from the
// user's settings: modules come only from the module cache. go get reads the
// go.mod of every module in thresh's graph, where go test downloads only
// what the build needs, so offline first resolves the graph, with the
// caller's own settings.
func offline(t *testing.T) {
	t.Helper()
	if err := graph(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
}

// initForTest runs init in dir, over a .thresh/go.mod that replaces thresh by
// this source tree where dir has none yet, and returns what init printed.
func initForTest(t *testing.T, dir string) string {
	t.Helper()
	offline(t)
	if _, err := os.Stat(filepath.Join(dir, ".thresh", "go.mod")); os.IsNotExist(err) {
		replaceGoMod(t, dir)
	}
	var stdout, stderr bytes.Buffer
	if err := initRepo(dir, testVersion, &stdout, &stderr); err != nil {
		t.Fatalf("init: %v\n%s", err, &stderr)
	}
	return stdout.String()
}

func writeTest(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestInitLayout: init writes the files thresh owns at their paths, scripts
// executable, makes .thresh/ a module that requires thresh as a tool, and
// writes the Claude Code settings. A second init writes nothing, and one after
// a hook changed writes that hook again, and, as an init over a seams file,
// says to generate the agent guidance again.
func TestInitLayout(t *testing.T) {
	dir := t.TempDir()
	out := initForTest(t, dir)
	for _, f := range []struct {
		rel  string
		mode os.FileMode
	}{
		{".thresh/thresh.yaml", 0o644},
		{".thresh/thresh", 0o755},
		{".thresh/hooks/run-thresh.sh", 0o755},
		{".thresh/hooks/thresh-deliver.sh", 0o755},
		{".thresh/hooks/checkout.sh", 0o644},
		{".claude/settings.json", 0o644},
	} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.rel)))
		if err != nil {
			t.Errorf("init wrote no %s: %v", f.rel, err)
			continue
		}
		if info.Mode().Perm() != f.mode {
			t.Errorf("%s has mode %v, want %v", f.rel, info.Mode().Perm(), f.mode)
		}
		if !strings.Contains(out, "wrote "+f.rel+"\n") {
			t.Errorf("init didn't say it wrote %s:\n%s", f.rel, out)
		}
		if f.rel == ".thresh/thresh.yaml" {
			continue
		}
		want, err := setup.ReadFile("setup/" + f.rel)
		if err != nil {
			t.Fatal(err)
		}
		if got := readTest(t, filepath.Join(dir, filepath.FromSlash(f.rel))); got != string(want) {
			t.Errorf("%s differs from thresh's:\n%s", f.rel, got)
		}
	}
	mod := readTest(t, filepath.Join(dir, ".thresh", "go.mod"))
	for _, want := range []string{"tool github.com/sdboyer/thresh\n", "github.com/sdboyer/thresh " + testVersion} {
		if !strings.Contains(mod, want) {
			t.Errorf(".thresh/go.mod lacks %q:\n%s", want, mod)
		}
	}

	if out := initForTest(t, dir); strings.Contains(out, "wrote ") {
		t.Errorf("a second init wrote files:\n%s", out)
	}
	hook := filepath.Join(dir, ".thresh", "hooks", "run-thresh.sh")
	writeTest(t, hook, "#!/bin/sh\n")
	if out := initForTest(t, dir); out != ".thresh/go.mod requires thresh "+testVersion+"\nwrote .thresh/hooks/run-thresh.sh\nNext: run '.thresh/thresh explain' to generate agent guidance for AGENTS.md again, as this thresh words it.\n" {
		t.Errorf("init after a hook changed printed:\n%s", out)
	}
	if info, err := os.Stat(hook); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("init left the hook as %v, %v", info, err)
	}
}

// TestInitVersion: init refuses a thresh whose version no module proxy
// serves, before it writes anything.
func TestInitVersion(t *testing.T) {
	for _, v := range []string{"", "(devel)", "v0.1.1-0.20261115210000-b5b06913fd77+dirty"} {
		dir := t.TempDir()
		var stdout, stderr bytes.Buffer
		err := initRepo(dir, v, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "go run github.com/sdboyer/thresh@latest init") {
			t.Errorf("init as version %q: %v", v, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) > 0 {
			t.Errorf("init as version %q wrote %v", v, entries)
		}
	}

	// A version the go command can't get fails init before it writes what
	// would run that thresh.
	offline(t)
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if err := initRepo(dir, "v9.9.9", &stdout, &stderr); err == nil {
		t.Fatalf("init as an unknown version succeeded:\n%s", &stdout)
	}
	var wrote []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			wrote = append(wrote, filepath.ToSlash(rel))
		}
		return err
	})
	if !slices.Equal(wrote, []string{".thresh/go.mod"}) {
		t.Errorf("init as an unknown version wrote %v", wrote)
	}
}

// TestInitSettings: init never edits a settings file that exists. Where it
// doesn't run thresh's hooks, init prints what to merge in; where it runs
// them, among settings of its own, init says nothing of it. A settings file
// that isn't JSON fails init.
func TestInitSettings(t *testing.T) {
	ours, err := setup.ReadFile("setup/" + settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var withHooks map[string]any
	if err := json.Unmarshal(ours, &withHooks); err != nil {
		t.Fatal(err)
	}
	withHooks["model"] = "opus"
	theirs, err := json.MarshalIndent(withHooks, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, settings string
		merge          bool
	}{
		{"no hooks", `{"model": "opus"}`, true},
		{"one hook of three", `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "\"$CLAUDE_PROJECT_DIR\"/.thresh/hooks/run-thresh.sh"}]}]}}`, true},
		{"every hook", string(theirs), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, filepath.FromSlash(settingsPath))
			writeTest(t, path, c.settings)
			out := initForTest(t, dir)
			if got := strings.Contains(out, "Merge thresh's hooks into it:\n"+string(ours)); got != c.merge {
				t.Errorf("init says to merge: %v, want %v:\n%s", got, c.merge, out)
			}
			if got := readTest(t, path); got != c.settings {
				t.Errorf("init changed %s:\n%s", settingsPath, got)
			}
		})
	}

	dir := t.TempDir()
	writeTest(t, filepath.Join(dir, filepath.FromSlash(settingsPath)), "{")
	offline(t)
	replaceGoMod(t, dir)
	var stdout, stderr bytes.Buffer
	if err := initRepo(dir, testVersion, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), settingsPath) {
		t.Errorf("init over a settings file that isn't JSON: %v", err)
	}
}

// TestWrapper: .thresh/thresh runs the thresh .thresh/go.mod requires, in the
// caller's directory, so its default --repo is that directory. A repo whose
// seams are still init's commented examples is told where to declare some.
func TestWrapper(t *testing.T) {
	dir := t.TempDir()
	initForTest(t, dir)
	run := func(args ...string) string {
		cmd := exec.Command(filepath.Join(".thresh", "thresh"), args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf(".thresh/thresh %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	if got := run("version"); got != "thresh "+testVersion+"\n" {
		t.Errorf(".thresh/thresh version printed %q", got)
	}
	if got := run("explain"); !strings.Contains(got, "No seams declared in .thresh/*.yaml.") || strings.Contains(got, "thresh init") {
		t.Errorf(".thresh/thresh explain, with only init's commented seams:\n%s", got)
	}
	// Run by name from its own directory, it finds its go.mod there.
	sh := exec.Command("sh", "thresh", "version")
	sh.Dir = filepath.Join(dir, ".thresh")
	if out, err := sh.CombinedOutput(); err != nil || string(out) != "thresh "+testVersion+"\n" {
		t.Errorf("sh thresh version, in .thresh: %q, %v", out, err)
	}
	writeTest(t, filepath.Join(dir, ".thresh", "thresh.yaml"), testSeams)
	if got := run("explain"); !strings.Contains(got, "**kernel** (`shared-kernel`)") {
		t.Errorf(".thresh/thresh explain didn't render the repo's seams:\n%s", got)
	}
}

// --- the hooks ---------------------------------------------------------------

// The seams of the repositories the hook tests make: one seam, kernel, whose
// one file is a.go.
const testSeams = `seams:
  kernel:
    kind: shared-kernel
    purpose: "a test's seam"
    paths: [a.go]
`

// What a.go says: as committed, after an edit to a comment only, and after an
// edit to its code. tapLine is what a tap about the code edit says.
const (
	committed   = "package a\n\nvar A = 1\n"
	commentOnly = "package a\n\n// A is one.\nvar A = 1\n"
	codeEdit    = "package a\n\nvar A = 2\n"
	tapLine     = "[shared-kernel: kernel] a.go"
)

// gitInit makes dir a git repository whose commits have an identity of their
// own and no signature, as fixture's do.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.email", "thresh@test")
	git(t, dir, "config", "user.name", "thresh test")
	git(t, dir, "config", "commit.gpgsign", "false")
}

// hookRepo makes a git repository whose first commit has a.go, and whose
// second is init's, with testSeams.
func hookRepo(t *testing.T) string {
	t.Helper()
	dir := evalTempDir(t)
	gitInit(t, dir)
	writeTest(t, filepath.Join(dir, "a.go"), committed)
	git(t, dir, "add", "a.go")
	git(t, dir, "commit", "-q", "-m", "a")
	initForTest(t, dir)
	writeTest(t, filepath.Join(dir, ".thresh", "thresh.yaml"), testSeams)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "thresh")
	return dir
}

// evalTempDir is t.TempDir with its symbolic links resolved, as a session's
// working directory is.
func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// hookEnv is the environment the hooks run in: the test's, with a tap log of
// the test's own.
func hookEnv(t *testing.T) []string {
	return append(os.Environ(), "THRESH_LOG="+filepath.Join(t.TempDir(), "taps.jsonl"))
}

// hook runs repo's hook of the given name, given input as Claude Code gives
// it, and returns what it printed. A hook that fails, or that writes to
// stderr, fails the test.
func hook(t *testing.T, env []string, repo, script string, input map[string]any) string {
	t.Helper()
	in, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(repo, ".thresh", "hooks", script))
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, &stderr)
	}
	if stderr.Len() > 0 {
		t.Errorf("%s wrote to stderr:\n%s", script, &stderr)
	}
	return string(out)
}

// stopInput is the Stop hook's input, as Claude Code gives it to a session
// working in cwd.
func stopInput(cwd string, active bool) map[string]any {
	return map[string]any{"hook_event_name": "Stop", "session_id": "s", "transcript_path": "", "cwd": cwd, "stop_hook_active": active}
}

// stop runs repo's Stop hook as a session working in cwd, and returns the
// message it printed, or "" where it printed nothing.
func stop(t *testing.T, env []string, repo, cwd string, active bool) string {
	t.Helper()
	out := hook(t, env, repo, "run-thresh.sh", stopInput(cwd, active))
	if out == "" {
		return ""
	}
	var v struct {
		SystemMessage string `json:"systemMessage"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.SystemMessage == "" {
		t.Fatalf("the Stop hook printed no systemMessage: %v\n%s", err, out)
	}
	return v.SystemMessage
}

// deliverInput is the deliver hook's input for the event, as Claude Code
// gives it to the session working in cwd.
func deliverInput(event, session, cwd string) map[string]any {
	in := map[string]any{"hook_event_name": event, "transcript_path": "", "cwd": cwd}
	if session != "" {
		in["session_id"] = session
	}
	return in
}

// deliver runs repo's deliver hook for the event, as the session working in
// cwd, and returns the context it gave, or "" where it printed nothing.
func deliver(t *testing.T, env []string, repo, event, session, cwd string) string {
	t.Helper()
	out := hook(t, env, repo, "thresh-deliver.sh", deliverInput(event, session, cwd))
	if out == "" {
		return ""
	}
	var v struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.HookSpecificOutput.AdditionalContext == "" {
		t.Fatalf("the deliver hook printed no additionalContext: %v\n%s", err, out)
	}
	if v.HookSpecificOutput.HookEventName != event {
		t.Errorf("the deliver hook's hookEventName is %q, for the event %q", v.HookSpecificOutput.HookEventName, event)
	}
	return v.HookSpecificOutput.AdditionalContext
}

// checkMessage fails the test where got lacks want, or, where want is "",
// where got is not empty.
func checkMessage(t *testing.T, got, want string) {
	t.Helper()
	switch {
	case want == "" && got != "":
		t.Errorf("want no message, got:\n%s", got)
	case !strings.Contains(got, want):
		t.Errorf("want a message with %q, got:\n%s", want, got)
	}
}

// TestStopHook: the Stop hook taps about a code edit to a seam's file, from
// anywhere in the checkout, and says nothing of a clean tree, an edit to a
// comment only, or a continuation. It says so where thresh can't run.
func TestStopHook(t *testing.T) {
	for _, c := range []struct {
		name   string
		seams  string // the seams file, where it isn't testSeams
		a      string // what a.go says when the hook runs
		sub    bool   // the session works in a subdirectory of the checkout
		active bool   // the turn is a Stop hook's continuation
		want   string // what the message says; "" for no message
	}{
		{name: "a clean tree", a: committed},
		{name: "a comment-only edit", a: commentOnly},
		{name: "a code edit", a: codeEdit, want: tapLine},
		{name: "a code edit, from a subdirectory", a: codeEdit, sub: true, want: tapLine},
		{name: "a code edit, in a continuation", a: codeEdit, active: true},
		{name: "an invalid seams file", seams: "seams:\n  kernel:\n    kind: no-such-kind\n", a: codeEdit, want: "thresh could not run"},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := hookRepo(t)
			if c.seams != "" {
				writeTest(t, filepath.Join(repo, ".thresh", "thresh.yaml"), c.seams)
			}
			writeTest(t, filepath.Join(repo, "a.go"), c.a)
			cwd := repo
			if c.sub {
				cwd = filepath.Join(repo, "sub")
				if err := os.Mkdir(cwd, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			checkMessage(t, stop(t, hookEnv(t), repo, cwd, c.active), c.want)
		})
	}
}

// TestDeliverHook: the deliver hook gives a session each tap once, for the
// event it runs for, and gives nothing without a session.
func TestDeliverHook(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	env := hookEnv(t)
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "", repo), "")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", repo), tapLine)
	checkMessage(t, deliver(t, env, repo, "UserPromptSubmit", "s", repo), "")
	checkMessage(t, deliver(t, env, repo, "UserPromptSubmit", "s2", repo), tapLine)
}

// TestHooksWorktree: the hooks check the checkout the session works in. A
// worktree inside the repository is a checkout of its own, whose own seams
// apply, and one whose commit has no .thresh/ declares none, though the
// checkout it sits in has an edit that taps.
func TestHooksWorktree(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	seams := filepath.Join(repo, "wt", "seams")
	none := filepath.Join(repo, "wt", "none")
	git(t, repo, "worktree", "add", "-q", "--detach", seams, "HEAD")
	git(t, repo, "worktree", "add", "-q", "--detach", none, "HEAD~1")
	env := hookEnv(t)
	checkMessage(t, stop(t, env, repo, repo, false), tapLine)
	checkMessage(t, stop(t, env, repo, seams, false), "")
	writeTest(t, filepath.Join(seams, "a.go"), codeEdit)
	checkMessage(t, stop(t, env, repo, seams, false), tapLine)
	writeTest(t, filepath.Join(none, "a.go"), codeEdit)
	checkMessage(t, stop(t, env, repo, none, false), "")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", none), "")
}

// TestHooksOwnThresh: the hooks run the thresh of the checkout they check,
// which in a worktree may be another version than the session's checkout's.
func TestHooksOwnThresh(t *testing.T) {
	repo := hookRepo(t)
	wt := filepath.Join(repo, "wt")
	git(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
	wrapper := filepath.Join(wt, ".thresh", "thresh")
	writeTest(t, wrapper, "#!/bin/sh\necho \"## Thresh: the worktree's own\"\n")
	if err := os.Chmod(wrapper, 0o755); err != nil {
		t.Fatal(err)
	}
	env := hookEnv(t)
	checkMessage(t, stop(t, env, repo, wt, false), "## Thresh: the worktree's own")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", wt), "## Thresh: the worktree's own")
}

// TestHooksHandOff: the session's hooks hand a worktree's input, as Claude
// Code gave it, to the worktree's own hooks of the same names, in the
// session's environment, so a checkout's own hooks check it. A hook that lost
// its executable bit is run all the same.
func TestHooksHandOff(t *testing.T) {
	for _, mode := range []os.FileMode{0o755, 0o644} {
		t.Run(mode.String(), func(t *testing.T) {
			repo := hookRepo(t)
			wt := filepath.Join(repo, "wt")
			git(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
			got := t.TempDir()
			stub := func(script, output string) {
				p := filepath.Join(wt, ".thresh", "hooks", script)
				writeTest(t, p, "#!/bin/sh\ncat > \"$GOT/"+script+".in\"\nprintf %s \"$CLAUDE_PROJECT_DIR\" > \"$GOT/"+script+".env\"\nprintf '%s\\n' '"+output+"'\n")
				if err := os.Chmod(p, mode); err != nil {
					t.Fatal(err)
				}
			}
			stub("run-thresh.sh", `{"systemMessage": "the Stop hook of the worktree"}`)
			stub("thresh-deliver.sh", `{"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": "the deliver hook of the worktree"}}`)
			env := append(hookEnv(t), "GOT="+got, "CLAUDE_PROJECT_DIR="+repo)
			checkMessage(t, stop(t, env, repo, wt, false), "the Stop hook of the worktree")
			checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", wt), "the deliver hook of the worktree")
			for script, input := range map[string]map[string]any{
				"run-thresh.sh":     stopInput(wt, false),
				"thresh-deliver.sh": deliverInput("PostToolUse", "s", wt),
			} {
				want, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				if in, err := os.ReadFile(filepath.Join(got, script+".in")); err != nil || string(in) != string(want) {
					t.Errorf("the worktree's %s was given %q, %v; want %q", script, in, err, want)
				}
				if dir, err := os.ReadFile(filepath.Join(got, script+".env")); err != nil || string(dir) != repo {
					t.Errorf("the worktree's %s ran with CLAUDE_PROJECT_DIR %q, %v; want %q", script, dir, err, repo)
				}
			}
		})
	}
}

// TestHooksHandOffOnce: input changes hands once at most. A hook handed
// another checkout's input checks that checkout itself, so hooks that
// disagree on whose a checkout is can't pass its input back and forth.
func TestHooksHandOffOnce(t *testing.T) {
	repo := hookRepo(t)
	wt := filepath.Join(repo, "wt")
	git(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
	writeTest(t, filepath.Join(wt, "a.go"), codeEdit)
	back := filepath.Join(wt, ".thresh", "hooks", "run-thresh.sh")
	writeTest(t, back, "#!/bin/sh\nexec '"+filepath.Join(repo, ".thresh", "hooks", "run-thresh.sh")+"'\n")
	if err := os.Chmod(back, 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := json.Marshal(stopInput(wt, false))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(repo, ".thresh", "hooks", "run-thresh.sh"))
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = hookEnv(t)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), tapLine) {
		t.Errorf("a Stop hook handed back the input it handed off: %v\n%s", err, out)
	}
}

// TestHooksNoHooks: a worktree whose .thresh/ declares seams but has no
// hooks, as one from before its setup, goes unchecked, quietly.
func TestHooksNoHooks(t *testing.T) {
	repo := hookRepo(t)
	wt := filepath.Join(repo, "wt")
	git(t, repo, "worktree", "add", "-q", "--detach", wt, "HEAD")
	if err := os.RemoveAll(filepath.Join(wt, ".thresh", "hooks")); err != nil {
		t.Fatal(err)
	}
	writeTest(t, filepath.Join(wt, "a.go"), codeEdit)
	env := hookEnv(t)
	checkMessage(t, stop(t, env, repo, wt, false), "")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", wt), "")
}

// TestHooksOtherRepository: the session's hooks run nothing a checkout of
// another repository has, neither its hooks nor its .thresh/thresh, whether
// it sits outside the session's checkout or inside it, and though the
// caller's environment says the input was handed off already. Such a
// checkout goes unchecked, quietly.
func TestHooksOtherRepository(t *testing.T) {
	for _, c := range []struct {
		name   string
		inside bool     // the other repository's checkout is inside the session's
		env    []string // added to the hooks' environment
	}{
		{name: "outside"},
		{name: "inside", inside: true},
		{name: "outside, handed off", env: []string{"THRESH_HANDED_OFF=1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			repo := hookRepo(t)
			other := evalTempDir(t)
			if c.inside {
				other = filepath.Join(repo, "other")
			}
			if err := os.MkdirAll(other, 0o755); err != nil {
				t.Fatal(err)
			}
			gitInit(t, other)
			ran := t.TempDir()
			for _, f := range []string{"thresh", "hooks/run-thresh.sh", "hooks/thresh-deliver.sh"} {
				p := filepath.Join(other, ".thresh", filepath.FromSlash(f))
				writeTest(t, p, "#!/bin/sh\ntouch '"+filepath.Join(ran, filepath.Base(f))+"'\n")
				if err := os.Chmod(p, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			env := append(hookEnv(t), c.env...)
			checkMessage(t, stop(t, env, repo, other, false), "")
			checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", other), "")
			if entries, err := os.ReadDir(ran); err != nil || len(entries) > 0 {
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Errorf("the session's hooks ran the other repository's %v, %v", names, err)
			}
		})
	}
}

// TestCheckoutTop: checkout_top finds the checkout an absolute path is in,
// whether or not the path still exists, and none for a relative path.
func TestCheckoutTop(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("setup", ".thresh", "hooks", "checkout.sh"))
	if err != nil {
		t.Fatal(err)
	}
	repo := evalTempDir(t)
	gitInit(t, repo)
	if err := os.Mkdir(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := evalTempDir(t)
	for _, c := range []struct{ cwd, dir, want string }{
		{repo, filepath.Join(repo, "sub"), repo},
		{repo, filepath.Join(repo, "gone", "deeper"), repo},
		{plain, plain, ""},
		{repo, "sub", ""},
		{repo, ".", ""},
		{plain, ".", ""},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		cmd := exec.CommandContext(ctx, "bash", "-c", `. "$1" && checkout_top "$2"`, "bash", script, c.dir)
		cmd.Dir = c.cwd
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil || string(out) != c.want {
			t.Errorf("checkout_top %s in %s: %q, %v; want %q", c.dir, c.cwd, out, err, c.want)
		}
	}
}

// TestHooksNoSeams: where the session works in no checkout, or in one without
// .thresh/, the hooks print nothing.
func TestHooksNoSeams(t *testing.T) {
	repo := hookRepo(t)
	plain := evalTempDir(t)
	bare := evalTempDir(t)
	gitInit(t, bare)
	writeTest(t, filepath.Join(bare, "a.go"), committed)
	git(t, bare, "add", "a.go")
	git(t, bare, "commit", "-q", "-m", "a")
	writeTest(t, filepath.Join(bare, "a.go"), codeEdit)
	env := hookEnv(t)
	for _, cwd := range []string{plain, bare} {
		checkMessage(t, stop(t, env, repo, cwd, false), "")
		checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", cwd), "")
	}
}

// TestStopHookDownloads: the go command's own output as it downloads what
// thresh needs, on a clone's first run, is no message. The go command
// downloads into a module cache of the test's own, from a proxy that is the
// test's module cache's downloads, so it needs no network.
func TestStopHookDownloads(t *testing.T) {
	repo := hookRepo(t)
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	proxy := filepath.Join(strings.TrimSpace(string(cache)), "cache", "download")
	env := append(hookEnv(t),
		"GOMODCACHE="+t.TempDir(), "GOFLAGS=-modcacherw",
		"GOPROXY=file://"+filepath.ToSlash(proxy))
	checkMessage(t, stop(t, env, repo, repo, false), "")
}

// pathOf makes a directory of links to the named programs, as found on the
// test's PATH, for a PATH that has those programs and no others.
func pathOf(t *testing.T, programs ...string) string {
	t.Helper()
	bin := t.TempDir()
	for _, p := range programs {
		path, err := exec.LookPath(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, p)); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// TestHooksNoGo: without go on PATH, the Stop hook says thresh could not run,
// at each Stop, and the deliver hook leaves that to the Stop hook.
func TestHooksNoGo(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	env := append(hookEnv(t), "PATH="+pathOf(t, "bash", "jq", "mktemp", "rm"))
	checkMessage(t, stop(t, env, repo, repo, false), "could not be built")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", repo), "")
}

// TestHooksBareName: a hook run by its bare name, from its own directory,
// finds the scripts beside it.
func TestHooksBareName(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	in, err := json.Marshal(map[string]any{"hook_event_name": "Stop", "session_id": "s", "cwd": repo})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "run-thresh.sh")
	cmd.Dir = filepath.Join(repo, ".thresh", "hooks")
	cmd.Env = hookEnv(t)
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), tapLine) {
		t.Errorf("bash run-thresh.sh, in .thresh/hooks: %v\n%s", err, out)
	}
}

// TestWrapperBuildsOnce: where the go command fails, the wrapper runs it
// once, and shows what it said.
func TestWrapperBuildsOnce(t *testing.T) {
	dir := t.TempDir()
	initForTest(t, dir)
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	fake := filepath.Join(bin, "go")
	writeTest(t, fake, "#!/bin/sh\necho run >> '"+calls+"'\necho 'go: no network' >&2\nexit 1\n")
	if err := os.Chmod(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(dir, ".thresh", "thresh"), "version")
	cmd.Env = append(os.Environ(), "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if want := "go: no network\nthresh: the thresh " + filepath.Join(dir, ".thresh") + "/go.mod names could not be built\n"; err == nil || string(out) != want {
		t.Errorf(".thresh/thresh version, with a go that fails: %v\n%s\nwant:\n%s", err, out, want)
	}
	if got := readTest(t, calls); got != "run\n" {
		t.Errorf("the wrapper ran go %d times", strings.Count(got, "run"))
	}
}

// TestHooksNoJq: without jq on PATH, the Stop hook says so, and the deliver
// hook leaves that to the Stop hook.
func TestHooksNoJq(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	env := append(hookEnv(t), "PATH="+pathOf(t, "bash"))
	checkMessage(t, stop(t, env, repo, repo, false), "need jq, which is not on PATH")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", repo), "")
}

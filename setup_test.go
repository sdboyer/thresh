package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

// offline keeps the go command in a test from the network and from the
// user's settings: modules come only from the module cache.
func offline(t *testing.T) {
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
// a hook changed writes that hook again.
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
	if out := initForTest(t, dir); out != "wrote .thresh/hooks/run-thresh.sh\n.thresh/go.mod requires thresh "+testVersion+"\n" {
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
// caller's directory, so its default --repo is that directory.
func TestWrapper(t *testing.T) {
	dir := t.TempDir()
	initForTest(t, dir)
	writeTest(t, filepath.Join(dir, ".thresh", "thresh.yaml"), testSeams)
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

// stop runs repo's Stop hook as a session working in cwd, and returns the
// message it printed, or "" where it printed nothing.
func stop(t *testing.T, env []string, repo, cwd string, active bool) string {
	t.Helper()
	out := hook(t, env, repo, "run-thresh.sh", map[string]any{
		"hook_event_name": "Stop", "session_id": "s", "transcript_path": "", "cwd": cwd, "stop_hook_active": active,
	})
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

// deliver runs repo's deliver hook for the event, as the session working in
// cwd, and returns the context it gave, or "" where it printed nothing.
func deliver(t *testing.T, env []string, repo, event, session, cwd string) string {
	t.Helper()
	in := map[string]any{"hook_event_name": event, "transcript_path": "", "cwd": cwd}
	if session != "" {
		in["session_id"] = session
	}
	out := hook(t, env, repo, "thresh-deliver.sh", in)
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

// TestHooksNoJq: without jq on PATH, the Stop hook says so, and the deliver
// hook leaves that to the Stop hook.
func TestHooksNoJq(t *testing.T) {
	repo := hookRepo(t)
	writeTest(t, filepath.Join(repo, "a.go"), codeEdit)
	env := append(hookEnv(t), "PATH="+pathOf(t, "bash"))
	checkMessage(t, stop(t, env, repo, repo, false), "need jq, which is not on PATH")
	checkMessage(t, deliver(t, env, repo, "PostToolUse", "s", repo), "")
}

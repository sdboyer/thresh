package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// setup is what init writes into a repo, at the same paths: thresh's wrapper
// and hooks under .thresh/, and the Claude Code settings that run the hooks.
//
//go:embed all:setup
var setup embed.FS

// settingsPath is where Claude Code reads a project's settings, which init
// writes only where the file doesn't exist yet.
const settingsPath = ".claude/settings.json"

// initRepo sets repo up for thresh. It sets .thresh/go.mod to require this
// thresh, of the given module version, as a Go tool, so every clone runs the
// same thresh; a version the go command can't get fails init before it writes
// anything that would run it. It scaffolds .thresh/thresh.yaml, with every kind
// as a commented example, where .thresh/ has no seams file yet. It writes the
// files thresh owns, the .thresh/thresh wrapper and the hooks. It writes the
// Claude Code settings that run the hooks where the repo has none, and
// otherwise says what to add. Run again, as by a newer thresh, it moves go.mod
// to its own version and writes the files it owns again, leaves the seams
// alone, and says to generate the agent guidance again, as explain's words
// are this thresh's.
func initRepo(repo, version string, stdout, stderr io.Writer) error {
	if version == "" || version == "(devel)" || strings.HasSuffix(version, "+dirty") {
		return fmt.Errorf("this thresh's version is %q, which no module proxy serves, so .thresh/go.mod can't require it. Run a released thresh's init: go run github.com/sdboyer/thresh@latest init", version)
	}
	dir := filepath.Join(repo, ".thresh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := requireThresh(dir, version, stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, ".thresh/go.mod requires thresh %s\n", version)
	seams, err := seamFiles(dir)
	if err != nil {
		return err
	}
	if len(seams) == 0 {
		if err := writeFile(repo, ".thresh/thresh.yaml", []byte(initTemplate), stdout); err != nil {
			return err
		}
	}
	var settings []byte
	err = fs.WalkDir(setup, "setup", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := setup.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "setup/")
		if rel == settingsPath {
			settings = data
			return nil
		}
		return writeFile(repo, rel, data, stdout)
	})
	if err != nil {
		return err
	}
	if err := wireHooks(repo, settings, stdout); err != nil {
		return err
	}
	if len(seams) == 0 {
		fmt.Fprintln(stdout, "Next: uncomment and edit the seams that apply in .thresh/thresh.yaml, then run '.thresh/thresh explain' to generate agent guidance for AGENTS.md.")
	} else {
		fmt.Fprintln(stdout, "Next: run '.thresh/thresh explain' to generate agent guidance for AGENTS.md again, as this thresh words it.")
	}
	return nil
}

// initOwns reports whether name, an entry of the .thresh/ directory, is one
// init writes there beside the seams: go.mod, go.sum, or one of setup's.
func initOwns(name string) bool {
	if name == "go.mod" || name == "go.sum" {
		return true
	}
	_, err := fs.Stat(setup, "setup/.thresh/"+name)
	return err == nil
}

// seamFiles lists the seams files in dir, the .thresh/ directory.
func seamFiles(dir string) ([]string, error) {
	var files []string
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		m, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, err
		}
		files = append(files, m...)
	}
	return files, nil
}

// writeFile writes data at rel, a slash-separated path in repo, and says so,
// where the file doesn't already have it. A file that starts with "#!" is a
// script, and executable.
func writeFile(repo, rel string, data []byte, stdout io.Writer) error {
	p := filepath.Join(repo, filepath.FromSlash(rel))
	mode := os.FileMode(0o644)
	if bytes.HasPrefix(data, []byte("#!")) {
		mode = 0o755
	}
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
		if info, err := os.Stat(p); err == nil && info.Mode().Perm() == mode {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(p, mode); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s\n", rel)
	return nil
}

// requireThresh makes dir, the .thresh/ directory, a Go module of its own,
// where it isn't one yet, that requires thresh of the given version as a tool.
// The go command's output goes to stderr.
func requireThresh(dir, version string, stderr io.Writer) error {
	goCmd := func(args ...string) error {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		cmd.Stdout = stderr
		cmd.Stderr = stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go %s in %s: %w", strings.Join(args, " "), dir, err)
		}
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); os.IsNotExist(err) {
		if err := goCmd("mod", "init", "thresh"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return goCmd("get", "-tool", "github.com/sdboyer/thresh@"+version)
}

// hookSettings is the part of Claude Code's settings that wires hooks: by
// event, the commands that run.
type hookSettings struct {
	Hooks map[string][]struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	} `json:"hooks"`
}

// wireHooks writes settings, the Claude Code settings that run thresh's hooks,
// where repo has no settings file, and otherwise says what to add, where the
// file doesn't run every hook settings does at its event already. It never
// edits a settings file that exists.
func wireHooks(repo string, settings []byte, stdout io.Writer) error {
	old, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(settingsPath)))
	if os.IsNotExist(err) {
		return writeFile(repo, settingsPath, settings, stdout)
	}
	if err != nil {
		return err
	}
	var want, have hookSettings
	if err := json.Unmarshal(settings, &want); err != nil {
		return err
	}
	if err := json.Unmarshal(old, &have); err != nil {
		return fmt.Errorf("%s: %w", settingsPath, err)
	}
	for event, groups := range want.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if !runs(have, event, h.Command) {
					fmt.Fprintf(stdout, "%s exists, so init leaves it alone. Merge thresh's hooks into it:\n%s", settingsPath, settings)
					return nil
				}
			}
		}
	}
	return nil
}

// runs reports whether s runs command at event.
func runs(s hookSettings, event, command string) bool {
	for _, g := range s.Hooks[event] {
		for _, h := range g.Hooks {
			if h.Command == command {
				return true
			}
		}
	}
	return false
}

const initTemplate = `# Thresh annotations for this repo. thresh validates this file at load: each
# kind takes a fixed set of fields, so a typo or a misplaced field is an error.
#
# A seam is a purpose, paths and a kind. purpose says why the seam exists, in
# your words: it is required, and thresh explain renders it, so it belongs here
# rather than in AGENTS.md prose. paths are plain globs; the kind decides what
# to look for. Every seam below is a commented example: uncomment the ones that
# apply (every line starting "  # ") and edit them. Then run '.thresh/thresh explain' to
# render them as guidance for agents.
#
# Quote any value starting with * or # ("*.go", "#Root"): in YAML those
# start an alias and a comment.
seams:
  # my-contract:
  #   # published-language: a versioned contract for consumers you CANNOT
  #   # enumerate. You owe them compatibility; a breaking change is loud even
  #   # when correct. Needs a format with a compatibility checker.
  #   kind: published-language
  #   purpose: clients we don't ship decode these; a breaking change strands them
  #   paths: ["schemas/*.cue"]
  #   format: thema

  # verdict-corpus:
  #   # published-language over a golden corpus: the contract is recorded
  #   # output, such as a checker's verdicts. section names the txtar section
  #   # holding it (omit for the whole file); headline says its first line is
  #   # the verdict, so a moved headline is loud and a reworded rest is a note.
  #   kind: published-language
  #   purpose: tools downstream match on these verdicts; a moved one misleads them
  #   paths: ["testdata/*.txtar"]
  #   format: golden
  #   section: out
  #   headline: true

  # core-types:
  #   # shared-kernel: code co-owned by contexts you CAN name. You owe them
  #   # consultation.
  #   kind: shared-kernel
  #   purpose: the API and storage layers both build on these types
  #   paths: [pkg/core/types.go]
  #   consult: [the API layer, the storage layer]

  # db-driver:
  #   # shared-kernel with watch: only changed lines mentioning these count.
  #   kind: shared-kernel
  #   purpose: every query is written against this driver's behavior
  #   paths: [go.mod]
  #   watch: [github.com/jackc/pgx]
  #   consult: [every query in pkg/storage]

  # connections:
  #   # choke-point: all construction of a type goes through the named functions.
  #   # Qualify the type (db.conn) to catch db.conn{} built in other packages too.
  #   kind: choke-point
  #   purpose: Open sets the timeouts and TLS config every connection needs
  #   paths: ["*.go"]
  #   type: conn
  #   onlyIn: [Open]

  # validators:
  #   # declared-set: an intentional, enumerated set of functions. An undeclared
  #   # addition is flagged; a declared one that disappears is noted.
  #   kind: declared-set
  #   purpose: validation belongs in the schema; each Go check is an exception
  #   paths: [validate.go]
  #   funcs: "check*"
  #   declared:
  #     checkShape: why this rule is enforced here and nowhere else

  # kernel-defs:
  #   # declared-set over CUE definitions (at any depth), instead of Go
  #   # functions. Hidden definitions are named _#X, so "*#*" covers both.
  #   kind: declared-set
  #   purpose: definitions close everything that flows through them
  #   paths: [schema/*.cue]
  #   defs: "*#*"
  #   declared:
  #     "#Root": why this must be a definition, not a regular field

  # cue-go-binding:
  #   # references-resolve: Go reaches into CUE by literal path
  #   # (cue.Str/Def/Hid); every such reference must resolve in the CUE files.
  #   kind: references-resolve
  #   purpose: the Go side reads the CUE by literal path
  #   go: ["*.go"]
  #   cue: ["*.cue"]
`

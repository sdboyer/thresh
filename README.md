# thresh

Taps your shoulder when a changeset crosses a boundary that warrants stepping back.
It **notifies, never gates**, and every tap is a **fact about the diff** you can verify
by looking at it — never an opinion.

Rice's theorem says you can't decide anything interesting about what a program *means*.
thresh doesn't argue; it threshes. It separates signal from chaff by properties you can
actually check — a major version moved, a guard got bypassed, a reference stopped
resolving — and leaves judging the grain to you. (A threshold is just a boundary with a
name.)

It exists because an agent (small context) and the human supervising it (can't read
the firehose) both have to work narrowly. Thresh is externalized peripheral vision:
it watches the few boundaries in a repo whose crossing is *consequential*, and says so
at the moment you'd otherwise forget to look wider.

A tap fires for one of two reasons, and the label says which:

- **consequence** — the change is far-reaching *even if correct*. A clean, intended
  breaking change to a published contract still fires. No linter serves this cell.
- **wrongness** — the change is probably a mistake (a guard was bypassed).

## The model: a seam is `purpose` + `paths` + `kind`

```yaml
# .thresh/thresh.yaml
seams:
  lineages:
    kind: published-language
    purpose: every lineage is a versioned contract its consumers bind to
    paths: ["exemplars/*.cue"]
    format: thema
  bindlineage:
    kind: choke-point
    purpose: BindLineage is where a lineage's validity is established
    paths: ["*.go"]
    type: baseLineage
    onlyIn: [BindLineage]
```

- **`purpose`** says why the seam exists, in your words. It's required, and `thresh explain`
  renders it under the seam, so the reason lives with the seam instead of in AGENTS.md
  prose that drifts from it.
- **`paths`** are plain globs. Deliberately dumb — precision is never the glob's job.
- **`kind`** is an analyzer from the catalog below. It decides what to look for in the
  files under its paths and whether to fire.

That's everything a user specifies. Each kind takes a fixed set of fields, so a typo or
a field from another kind is rejected at load, with its file and line. Seams are keyed by
name so taps carry a stable name, and every `.thresh/*.yaml` is read: split seams across
files as you like, but a name declared twice is an error. A `.thresh/` holding files but no
YAML is an error too, so a config this thresh can't read never passes for one that declares
nothing. Reuse a path set with a YAML anchor (`paths: &go ["*.go"]`, then `go: *go`).

## The catalog

The deciding distinction between the two *consequence* kinds is whether the consumers of
a thing are **enumerable**: if you can't name them you owe **compatibility**; if you can,
you owe **consultation**.

| kind | fires when | fires on |
|---|---|---|
| `published-language` | a versioned contract changes; its format says breaking (loud) or compatible (note). `format: "thema"` reads the versions each lineage declares as its `schemas` keys (`"1": "0"` is version 1.0); a new major is loud; a new minor, or versions in a file that declared none before, is a note. `format: "golden"` treats recorded output (a whole file, or a txtar `section`) as the contract: a moved output is loud, a new one is a note, and with `headline: true` only a moved first line is loud. A covered file the format can read nothing from gets a note: the seam is misconfigured. | consequence |
| `shared-kernel` | co-owned code changes (meaning-bearing changes only); the tap names who to `consult`. `watch` restricts it to changed lines mentioning given strings. | consequence |
| `choke-point` | a guarded `type` is constructed (`T{}`, `&T{}`, `new(T)`, generic `T[X]{}`) outside the functions in `onlyIn`, on changed lines. A bare `type: T` matches only unqualified constructions; `type: pkg.T` matches `pkg.T{}` from other packages (an import alias resolves to its path) and a bare `T{}` inside package `pkg`. | wrongness |
| `declared-set` | a Go function matching `funcs`, or a CUE definition (at any depth) matching `defs`, is added without being in `declared` (loud), or a declared one disappears (note). Bodies are not its concern. | wrongness |
| `references-resolve` | a Go literal reference into CUE (`cue.Str/Def/Hid`) no longer resolves — checked across *all* Go files, since a CUE rename breaks files you never touched. | wrongness |

Comment-only and whitespace-only edits never fire, for any kind.

## Install

A repo runs its own thresh. `thresh init` makes the repo's `.thresh/` a Go module that
requires thresh as a tool, and `.thresh/thresh` runs the version it requires, so every
clone of the repo runs the same thresh the same way. That needs Go, and the Claude Code
hooks need jq. To set a repo up, run a released thresh's init at its root:

```sh
go run github.com/sdboyer/thresh@latest init
```

The tap log is yours, across repos, and so are `thresh pending`, `thresh stats` and the
`thresh-sweep` skill that read it. For those, put a `thresh` on your PATH. Download a
release for macOS or Linux (amd64, arm64) from
[Releases](https://github.com/sdboyer/thresh/releases), whose archives also have the
`thresh-sweep` skill, or build it with Go:

```sh
go install github.com/sdboyer/thresh@latest
```

`thresh version` names the release a binary is and the commit it was built from.

Thresh's hooks run from a repo's own `.claude/settings.json`, which init writes, and a
repo init hasn't set up goes unchecked. Where `~/.claude/settings.json` runs thresh's hooks
too, as `~/.claude/hooks/run-thresh.sh` and `~/.claude/hooks/thresh-deliver.sh`, they run
beside a repo's own, with the thresh on your PATH: remove them from it, and delete the
scripts.

## Usage

In a repo `thresh init` has set up:

```sh
.thresh/thresh check              # uncommitted working tree vs HEAD (includes untracked files); on a clean tree, names the range for commits HEAD is ahead by
.thresh/thresh check main..HEAD   # the commits on HEAD since it left main, from their merge base (A...B is the same)
.thresh/thresh check --json
.thresh/thresh check --session S --new   # only taps this session hasn't been told about (the delivery hook)
.thresh/thresh explain            # render the seams as agent guidance; pipe into AGENTS.md
```

Output:

```
## Thresh
⚑ STEP BACK [published-language: lineages] exemplars/narrowing.cue  #3f9a2c1e7b04
    breaking change: max version 1.0 → 2.0 (major bump). Consumers you don't control depend on this contract.
· [shared-kernel: lineage-kernel] lineage.cue  #b81d07e45a2c
    co-owned kernel changed: #Lineage. Consult: every lineage author; the Go facade.
```

`check` exits 0 whether or not it found anything — signals are not failures. It exits
non-zero only when it *couldn't run* (invalid annotations, not a git repo).

## Connecting it to a repo and to Claude Code

1. **Set up:** `go run github.com/sdboyer/thresh@latest init` at the repo's root. It writes:
   - `.thresh/thresh.yaml`, with every kind as a commented example, where `.thresh/` has
     no seams file yet;
   - `.thresh/go.mod` and `.thresh/go.sum`, which make `.thresh/` a Go module of its own
     that requires this thresh as a tool;
   - `.thresh/thresh`, which runs that thresh in your directory;
   - `.thresh/hooks/`, the Claude Code hooks;
   - `.claude/settings.json`, which runs the hooks, where the repo has none. Where it has
     one, init leaves it alone, and prints the hooks to merge into it.

   Commit them all. To move a repo to another thresh, run that thresh's init
   (`go run github.com/sdboyer/thresh@vX.Y.Z init`): it moves `.thresh/go.mod` to its
   version, writes its own `.thresh/thresh` and hooks, and leaves the seams alone.
2. **Annotate:** keep the seams that apply. This is the real work, and the only part of
   the setup that is the repo's own.
3. **Agent guidance:** `.thresh/thresh explain > AGENTS.md` (or into a section of it). It
   is generated from the annotations, so it cannot drift from them.
4. **Automatic taps at end of turn:** the Stop hook, `.thresh/hooks/run-thresh.sh`. It
   checks the git checkout the session works in, a worktree of the repo included, by
   that checkout's own hooks and its own `.thresh/thresh`, so the hooks, thresh and the
   seams that check a checkout are all of one commit. A checkout of another repo goes
   unchecked, and nothing it has runs; so does a checkout whose `.thresh/` has no hooks,
   as one from before its setup. It never blocks, and surfaces a loud warning (never
   silence) if thresh can't run, as with invalid annotations.
5. **Taps to the agent:** the Stop hook's message reaches only you.
   `.thresh/hooks/thresh-deliver.sh` runs after each edit (PostToolUse, matcher
   `Edit|Write|MultiEdit|NotebookEdit`) and before each prompt (UserPromptSubmit). It
   checks the checkout as the Stop hook does, and hands the agent each tap, with its ID,
   as context: once per session, and again only if the tap's message changes.

## The tap log: did a tap help?

Every tap carries an ID (`#05d3ff82b7c0` in text, `id` in `--json`), and every `check` that
taps something appends it to a per-user log: `$THRESH_LOG`, default
`$XDG_STATE_HOME/thresh/taps.jsonl` (`~/.local/state/...`). A tap's identity is the repo's
root commit, the base commit (HEAD for the working tree; the merge base for a range), kind,
seam, file and level. The same crossing re-checked every turn is one tap, even as its message
drifts; a new base is a new tap. Each record also carries provenance: the origin remote,
checkout path, base/head, session and transcript (when the hooks pass them), the seam's config
hash, and the thresh revision. Events have unique IDs and hosts, so logs from many machines
merge by concatenation.

Once it's clear whether a tap was useful, whoever knows records a verdict:

```sh
.thresh/thresh verdict 05d3ff --by origin --useful yes --evidence "moved the construction into Build"
thresh verdict 05d3ff --by sweep  --inaccurate  --evidence "Sneaky() constructs *other*, not guarded"
thresh pending [--repo DIR] [--json]    # taps nobody has given a verdict on
thresh stats [--json]                   # by kind, repo and seam: via hook, verdicted, yes/no/unclear, inaccurate, useful rate
```

`stats`' **via hook** column (`delivered` in `--json`) is the share of taps the delivery hook
handed to an agent. A tap an agent saw by running `thresh check` itself isn't counted there,
so it can sit far below **verdicted**: the verdicts show the taps reached someone.

- **yes**: the tap caused or confirmed something observable: the diff changed, a co-owner
  was consulted, a version or compatibility decision was revisited, or the crossing was
  explicitly confirmed as intended.
- **no**: true, but nothing followed and nothing needed to.
- **unclear**: can't be determined.
- **`--inaccurate`**: the tap misstated the diff. That's a bug report, so it's kept out of
  the useful rate.

`--by` is `origin` (the agent that was tapped), `sweep` (a later reviewer) or `human`. The
effective verdict is human, then origin, then sweep, and `stats` counts origin/sweep
disagreements. The protocol is included in every delivery to the agent and in
`thresh explain`. The `skills/thresh-sweep` Claude Code skill resolves whatever the origin
agent left pending, from the transcripts and the git history that followed.

Verdicts are judgments, and they never feed back into what `check` reports.

## Runtime requirements

`git`. Nothing else: annotations are YAML, validated in Go (`go.yaml.in/yaml/v3` is the one
dependency), and analysis uses `go/parser` (the target need not build). A repo `thresh init`
set up runs thresh through the go command, so it needs Go, and its hooks need jq.

## Layout

```
main.go           CLI: check / explain / init
config.go         loads .thresh/*.yaml; each kind's closed field set, and validation
kinds.go          the uniform contract every kind satisfies, and the changeset (from git)
extract_text.go   format-agnostic extractors: touched(), changed lines, watched substrings
extract_go.go     Go extractors (go/parser): funcs, constructions, literal CUE references
extract_cue.go    CUE extractors: definitions + spans, labels, lineage version keys (thema)
kind_*.go         one file per kind; each is extract → trivial decision
taplog.go         the tap log: tap identity, repo identity, events, delivery
review.go         verdict / pending / stats over the tap log; the verdict protocol
explain.go        the consultative surface
init.go           setting a repo up, and the seams scaffold
setup/            what init writes into a repo: .thresh/thresh, the Stop hook (to you) and
                  the delivery hook (to the agent) in .thresh/hooks/, and .claude/settings.json
skills/           the thresh-sweep skill
thresh_test.go    the scenarios: every kind, loud and silent, on a fresh fixture repo each
taplog_test.go    tap identity, logging, delivery, verdicts, pending, stats
setup_test.go     init, .thresh/thresh and the hooks, on fresh git repos
testdata/fixture/ a small synthetic repo the scenarios mutate (needs only git)
```

Verify with `go test ./...`.

See `AGENTS.md` for the design constraints that govern changes to this tool.

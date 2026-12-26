# Fuse

> **Symbol-aware Git merge driver. Auto-resolves the conflicts that shouldn't exist — and never does worse than git.**

> **Embedded Grove:** Fuse links Grove directly and opens the on-disk index in-process. No `grove serve` daemon, no `grove_url`, no token — if old docs mention them, you're on a pre-embedded build.

---

You're running multiple AI agents in parallel. Or an agent and your human developers. They all commit to the same files.

Git sees lines. It doesn't know your agent changed `Login()` while your human changed `validatePassword()` in the same file. They're different functions — structurally independent — but they happen to occupy adjacent lines. Git declares a conflict. A developer stops, opens a merge tool, manually resolves something that was never actually conflicting, and goes back to work.

Multiply that by a hundred agent PRs a week.

Fuse replaces git's line-level merge with an escalation ladder. Anything git can merge cleanly, fuse merges byte-for-byte identically. Where git conflicts, fuse escalates: first a finer-grained line merge, then a Tree-sitter symbol merge that understands that two changes to different symbols never conflict, regardless of where they appear in the file. Every auto-merged result is re-parsed before it ships — a merge that doesn't parse is discarded and surfaced as a conflict instead. The conflicts that survive all of that get git markers plus an AI-ready handoff prompt with Grove blast-radius context, and `fuse resolve --agent` can hand them to an agent in one command.

---

## How It Works

```
git merge <branch>
     │  .gitattributes: *.go merge=fuse
     ▼
fuse merge %O %A %B %P
     │
     ▼
┌──────────────────────────────────────────────────────────────┐
│  Escalation ladder                                           │
│                                                              │
│  1. git-equivalent line merge   clean + parses? → ship       │
│     (byte-for-byte git semantics — fuse is never worse       │
│      than git)                                               │
│  2. fine-grained LCS line merge clean + parses? → ship       │
│     (resolves adjacent-but-disjoint edits git rejects)       │
│  3. symbol merge (Tree-sitter)  clean + parses? → ship       │
│     (resolves same-location additions, distinct-symbol       │
│      edits, independent methods of one class)                │
│                                                              │
│  validation gate: every clean result is re-parsed            │
│  (tree-sitter + stdlib go/parser for Go); failures are       │
│  surfaced as conflicts, never silently shipped               │
│                                                              │
│  alongside: Grove blast radius + breaking-change detection   │
│  (cross-file impact of changed exports, both sides)          │
└──────────────────────────────┬───────────────────────────────┘
                               │
                  ┌────────────┴─────────────┐
                  ▼                          ▼
          Auto-resolved               Unresolvable
          Write merged file     Conflict markers +
          Exit 0                .git/fuse/conflict-<sha>.md
                                Exit 1
```

---

## Measured Accuracy

Fuse ships with its own benchmark: `fuse bench <repo>` replays every merge
commit in a repository's history, re-merges each file both branches modified,
and scores the result against the resolution the humans actually committed.

Replayed across five real repositories (2026-06-12, `--limit 400`,
code files where git conflicted):

| Repo | Language | git conflicted | fuse resolved | byte-match human |
|------|----------|---------------:|--------------:|-----------------:|
| [gin](https://github.com/gin-gonic/gin) | Go | 15 | 5 (33%) | 3 (60%) |
| [express](https://github.com/expressjs/express) | JavaScript | 135 | 133 (99%) | 47 (35%) |
| [socket.io](https://github.com/socketio/socket.io) | JavaScript | 9 | 7 (78%) | 1 (14%) |
| [flask](https://github.com/pallets/flask) | Python | 28 | 23 (82%) | 9 (39%) |
| [requests](https://github.com/psf/requests) | Python | 2 | 1 (50%) | 1 (100%) |

And on every file git auto-merges, fuse is clean as well — **100% parity on
all five repos** (gin 73/73, express 301/301, flask 107/107, requests 41/41,
socket.io 117/117), with fuse's auto-merge bytes matching the human result
exactly as often as git's do.

Two properties matter more than the headline rate:

- **Parity:** on every file git can merge, fuse produces the identical bytes.
  (Files whose inputs don't even parse — e.g. DSLs hiding behind a `.js`
  extension — are now merged strictly line-level, like git, instead of
  being reconstructed from unreliable symbol extractions.)
- **No silent corruption:** every auto-merge is re-parsed; anything suspect
  becomes an explicit conflict.

"Byte-match human" is a hard bar: humans often make unrelated edits while
resolving, so a non-match is not necessarily a wrong merge. `fuse bench`
prints per-language tables (`per language:`) on any repo.

Run it on your own history: `fuse bench . --limit 200`. Numbers vary by
codebase and conflict style; measure, don't trust.

---

## Conflict Classification

Fuse classifies every conflict before choosing a resolution strategy:

| Class | Description |
|-------|-------------|
| `INCREMENTAL` | Additive changes to different parts of a symbol |
| `STRUCTURAL` | One branch renamed or moved a symbol |
| `CONFIGURATIONAL` | Changes to config/dependency files |
| `ARCHITECTURAL` | Cross-file interface or API change |
| `COMPLEX` | Interleaved logic changes |

The classification drives handoff prompt content and audit records.

---

## AI Handoff

When Fuse cannot resolve a conflict, it writes a structured prompt to `.git/fuse/conflict-<hash>.md`:

- All three versions of the conflicting symbols (base, ours, theirs)
- Symbol signatures from all three versions
- Grove blast radius: what other files reference the changed symbols
- Grove breaking-change analysis: what callers would break under each version
- A resolution task with explicit output contract

Close the loop in one command:

```bash
# Pipe the prompt into any agent CLI; validate; write the resolution.
fuse resolve .git/fuse/conflict-abc123.md --agent "claude -p" --apply
```

The agent contract is plain: prompt on stdin, complete resolved file on
stdout. Fuse validates the output before it touches your working tree —
non-empty, no conflict markers, parses cleanly — and rejects anything else.
Set `resolve.agent_cmd` in `fuse.yaml` to make `--agent` the default.

---

## GitHub Action

Merge drivers are local-only, but agent PR conflicts live on the server. The
bundled composite action keeps agent branches mergeable: it installs fuse,
registers the driver (via `.git/info/attributes` — nothing in your tree),
merges the base branch into the PR branch, and optionally pushes the result.

```yaml
name: fuse-merge
on: pull_request

jobs:
  merge:
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.head_ref }}
          fetch-depth: 0
      - uses: provasign/fuse@main
        with:
          push: 'true'
```

When fuse can't resolve everything, the job fails with the list of conflicted
files and AI handoff prompts under `.git/fuse/`. For the fully automated
path, add a follow-up step that hands each prompt to an agent, applies the
validated resolution, and pushes:

```yaml
      - uses: provasign/fuse@main
        id: fuse
        continue-on-error: true
        with:
          push: 'true'
      - name: AI-resolve remaining conflicts
        if: steps.fuse.outputs.resolved == 'false'
        env:
          ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
        run: |
          for prompt in .git/fuse/conflict-*.md; do
            [ -e "$prompt" ] || continue
            fuse resolve "$prompt" --agent "claude -p" --apply
          done
          git add -A
          git -c user.name=fuse-bot -c user.email=bot@users.noreply.github.com             commit -m "fuse: AI-resolved merge conflicts"
          git push
```

Every agent resolution passes the same validation gate as local resolves —
non-empty, no conflict markers, parses — before it is written.

---

## Why not mergiraf?

[Mergiraf](https://mergiraf.org) is an excellent structured merge driver, and
if you only want syntax-aware single-file merging you should consider it.
Fuse exists for the layer above:

- **Cross-file awareness.** Fuse queries Grove's code graph for blast radius
  and breaking-change analysis — "this merge removes an export that 6 files
  call" is information no single-file merger can produce.
- **AI handoff.** Unresolvable conflicts become agent-ready prompts with all
  three versions plus graph context, and `fuse resolve --agent` applies the
  agent's validated resolution.
- **Audit trail.** Every decision is recorded in `.git/fuse/audit.json` —
  what was merged, by which strategy, at what confidence.
- **Graph drift evidence.** Every auto-merge also records the structural
  code-graph delta it produced in `.git/fuse/drift.json`: which symbols were
  added, removed, or changed, and which changes break the exported surface
  (old vs. new signature). Drift is matched by stable symbol identity via
  Grove's graph diff, so line shifts don't register — only real structural
  change does. This is the raw material for telling a concurrent agent
  *"the ground shifted under you: `Login()` changed"* mid-task. Advisory and
  fail-open; `fuse status` summarizes it.

---

## Installation

**Homebrew (macOS / Linux):**

```bash
brew install provasign/tap/fuse   # one tap for the family
```

**Binary install:**

```bash
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/provasign/fuse/main/install.sh | bash

# Windows (PowerShell)
irm https://raw.githubusercontent.com/provasign/fuse/main/install.ps1 | iex

# Pin a specific version
VERSION=v0.4.0 curl -fsSL https://raw.githubusercontent.com/provasign/fuse/main/install.sh | bash
```

Installs to `~/bin` by default. Set `INSTALL_DIR=/usr/local/bin` to override.

**Build from source:**

```bash
make build    # compile ./bin/fuse
make install  # install to $GOPATH/bin
```

**One-command setup (recommended):**

```bash
fuse init
```

`fuse init` does everything a repo needs:

1. Registers fuse as the git merge driver (git config + `.gitattributes`),
   so plain `git merge` / `git rebase` resolves structural conflicts
   symbol-by-symbol and records drift evidence in `.git/fuse/drift.json`.
2. Registers the `fuse` MCP server with every detected AI coding tool —
   Claude Code (`.mcp.json`), Cursor, Windsurf, VS Code, Zed, Codex CLI.
3. Writes steering instructions so agents use the `fuse_*` tools correctly —
   `CLAUDE.md`, `.cursorrules`, `.windsurfrules`, `AGENTS.md`, `GEMINI.md`,
   `.github/copilot-instructions.md`, `.clinerules`, Devin, Kiro.

Re-running `fuse init` is idempotent: it refreshes a stale steering section
in place, never duplicates `.gitattributes` lines, and leaves an
already-correct `.mcp.json` untouched (rewriting it would reset Claude
Code's approval state). Flags: `--global` writes MCP config to user-level
files (`~/.claude.json`, `~/.cursor/mcp.json`, …) instead of the project;
`--skip-driver` skips the merge-driver registration.

**Merge driver only:**

```bash
fuse install
```

This sets `merge.fuse.name` / `merge.fuse.driver` in the repo's git config
and appends the supported patterns to `.gitattributes`:

```
*.go   merge=fuse
*.ts   merge=fuse
*.py   merge=fuse
*.java merge=fuse
*.rs   merge=fuse
...
```

To register for all repositories instead, set the driver globally yourself:

```bash
git config --global merge.fuse.name "Fuse semantic merge driver"
git config --global merge.fuse.driver "fuse merge %O %A %B %P"
```

---

## CLI Reference

```bash
fuse init [dir] [--global] [--skip-driver]  # full setup: merge driver + MCP + agent steering
fuse install                    # register git driver + .gitattributes in this repo (driver only)
fuse uninstall                  # remove git driver registration
fuse merge <base> <ours> <theirs> [path]    # manual invocation (normally called by git)
fuse preview <base> <ours> <theirs>         # print merged result without writing
fuse resolve <conflict-file> [--agent <cmd>] [--apply]   # AI-resolve a conflict
fuse bench [repo] [--limit N] [--json]      # replay merge history, score accuracy
fuse check <file>               # breaking changes vs HEAD
fuse impact <file-or-symbol>    # blast radius via Grove
fuse deps <file>                # dependency edges via Grove
fuse status                     # show recent merge decisions from the audit log
fuse config                     # print resolved configuration
fuse mcp [dir]                  # stdio MCP server (agent integration)
```

---

## Configuration

`fuse.yaml` in the project root:

```yaml
merge:
  handoff_threshold: 0.30        # below this, emit a handoff prompt
  enable_breaking_change: true   # Grove-backed breaking-change detection
  enable_context: true           # Grove context in handoff prompts
  enable_drift: true             # record per-merge graph drift evidence
  grove_required: true           # fail if the Grove index can't be opened
  auto_index: true               # build/refresh the Grove index before merges

resolve:
  agent_cmd: "claude -p"         # default agent for `fuse resolve`
```

---

## Grove Integration

Fuse embeds [Grove](https://github.com/provasign/grove) as a library and
opens the repository's `.grove/` index in-process — no daemon. Grove provides
the cross-file blast radius and breaking-change detection that make handoff
prompts meaningful.

On first use in a fresh clone the index is empty; with `merge.auto_index`
(default on) fuse builds it automatically and delta-refreshes it before
merges so impact data reflects the working tree. Without Grove data, fuse
still merges — it just loses cross-file analysis.

---

## Tree-sitter Usage

Fuse parses the three in-memory merge versions (base, ours, theirs) as
strings with Tree-sitter, independent of Grove's on-disk indexing — a merge
needs the same file in three states simultaneously. Merged output is
re-parsed before shipping; for Go, the stdlib parser is also consulted
because tree-sitter's Go grammar tolerates constructs `gofmt` rejects.

---

## Language Support

Symbol-level merge: Go, TypeScript, TSX, JavaScript, Python, Java, Rust.
Config formats (JSON, YAML, TOML): line merge first. On conflict the three
versions are merged as data, and the result is accepted only as the authors'
own text that parses to exactly that data: comments, order, every YAML document
and every digit stay. When the two changes disagree, or one side deleted what
the other changed, it is a conflict with git's markers. Everything else: git-equivalent line merge.

---

## Audit Log

Every merge decision is appended to `.git/fuse/audit.json`:

```json
{
  "timestamp": "2026-06-11T14:23:01Z",
  "file": "internal/auth/login.go",
  "language": "go",
  "strategy": "symbol",
  "conflictType": "INCREMENTAL",
  "severity": "LOW",
  "confidence": 0.92,
  "autoMerged": true,
  "breakingChanges": 0
}
```

`fuse status` prints the recent entries.

---

## Quick Start

```bash
# Build
make build

# Full setup: merge driver + MCP registration + agent steering instructions
./bin/fuse init

# Or merge driver only
./bin/fuse install

# Show resolved config
./bin/fuse config

# Test a three-way merge directly (no Git required)
./bin/fuse merge base.go ours.go theirs.go path/in/repo.go
# Exit 0 = clean; Exit 1 = conflict markers written to ours.go

# Score fuse against your own merge history
./bin/fuse bench . --limit 200

# Agent integration: stdio MCP server with four tools
./bin/fuse mcp .
```

## MCP Tools

`fuse mcp` exposes fuse to agents the same way `grove mcp` and `prism mcp`
do: stdio JSON-RPC, no ports, no tokens. Four tools, deliberately few and
terse — results are summary-first (verdict + counts; detail only where
conflicts exist) and compact JSON, because they land in an agent's context
window:

| Tool | Purpose |
|------|---------|
| `fuse_merge_check` | Dry-run semantic merge of HEAD vs a ref — "will my work merge cleanly?" before pushing. The killer tool: merge conflicts become pre-push feedback instead of failures. |
| `fuse_preview` | Three-way merge of in-memory content; returns merged text + conflict flag. |
| `fuse_resolve` | Fetch a handoff prompt for in-context resolution; validate and optionally apply the resolution. |
| `fuse_impact` | Grove blast radius for a file/symbol — self-check before finishing a task. |

There is no HTTP server. PR conflict resolution in CI is the GitHub
Action's job; agents use MCP; git invokes the merge driver; humans use the
CLI.

---

## Troubleshooting

**`git merge` still produces ordinary conflicts.** The driver only fires
for paths listed in `.gitattributes`. Check both halves of the registration:

```bash
git config merge.fuse.driver              # → fuse merge %O %A %B %P
git check-attr merge -- path/to/file.go   # → merge: fuse
```

If `check-attr` says `unspecified`, `.gitattributes` is missing the pattern
or isn't committed on the branch being merged. Note that `git config` is
per-clone: every clone runs `fuse init` (or `fuse install`) once, while
`.gitattributes` travels with the repo.

**`fuse: command not found` during a merge, but `fuse version` works in
your shell.** Git runs merge drivers through a non-interactive shell with a
possibly shorter `PATH`. Install fuse somewhere global, or register an
absolute path:
`git config merge.fuse.driver "/opt/homebrew/bin/fuse merge %O %A %B %P"`.

**An old version keeps running.** `which fuse` — a stale copy earlier in
`PATH` (commonly `~/bin`) shadows a newer install. Remove it or symlink it
to the new binary.

**`fuse init` says "not a git repository".** The driver registers into a
repo's `.git/config`. Run it inside the repo or pass the path
(`fuse init path/to/repo`); use `--skip-driver` for agent integration only.

**The fuse_* MCP tools don't appear in the agent.** MCP servers load at
session start — restart the agent session after `fuse init`. In Claude
Code, confirm `.mcp.json` has the `fuse` entry and approve the server when
prompted.

**Merges are slow on a huge repo.** The first merge builds the Grove index;
delta indexing makes subsequent merges cheap. Native analyzers default to a
5 s timeout — set `GROVE_NATIVE_TIMEOUT=60s` on very large repos. Timeouts
degrade gracefully and never block the merge.

**A merge still produced conflict markers.** Both sides changed the same
symbol in incompatible ways — that is the designed escalation, not a
failure. The handoff prompt is in `.git/fuse/`; resolve it with
`fuse resolve <file> --agent "claude -p" --apply` or via the `fuse_resolve`
MCP tool.

**Undo everything.** `fuse uninstall` removes the git config; delete the
`merge=fuse` lines from `.gitattributes`. Merges revert to git's standard
behavior immediately — fuse never changes how history is stored.

---

## Status

The merge pipeline is benchmarked against real merge history (`fuse bench`)
with two hard invariants: byte-parity with git wherever git succeeds, and no
auto-merge ships without re-parsing cleanly. Symbol-level merge covers 7
languages plus structural config merge for JSON/YAML/TOML. Grove-backed
breaking-change detection, AI handoff with agent integration
(`fuse resolve --agent`), and an append-only audit log round out the loop.

Run `make test` for the test suite.

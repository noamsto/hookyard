> [!WARNING]
> **hookyard will be archived on or around December 19, 2026.** I'm no longer maintaining it. Once archived, the repository is read-only: no new issues, pull requests or comments, and CI and new releases stop, including pushes to dispatcher.cachix.org. The code, existing releases and the `github:noamsto/hookyard` flake input stay available.

# hookyard

**Write an agent hook once. Run it in Claude Code, Codex, Cursor and Pi.**

Every coding agent has its own hook config, its own event names and its own
payload shape. hookyard is one static binary that sits between them and your
handlers: declare each handler once in a manifest, and hookyard registers it
with every engine, translates each hook call into one normalized envelope, and
answers each engine in the format it expects.

- **One manifest, four engines.** No per-agent copies of the same guard.
- **Deny wins.** Handlers run concurrently and their verdicts fold
  `deny > ask > allow`; a handler with nothing to say never overrides one that
  objects.
- **Bounded.** Every call shares one 4.5s deadline, so a slow or broken handler
  abstains instead of hanging the agent.
- **On the record.** Every routed call is appended to a local event log, so a
  guard that quietly stopped firing shows up after the fact.
- **`hookyard doctor`** checks trust, registration and router paths per engine.

## Status

**Yard mode** ships today: machine-wide install, routing and the event record,
aimed at Nix users and at guards that need machine-wide enforcement.
**Build mode**, generating per-engine plugin hooks so end users never see
hookyard, is the planned open-source default and not yet implemented
([design §3.1](docs/design/hookyard.md)). What comes next is in the
[roadmap](docs/roadmap.md).

## How it works

Manifests from any number of repos fold into one `hookyard install` pass, out
to Codex's, Cursor's and Pi's native config plus hookyard's own state table.
`hookyard emit` is a separate pass Nix runs at build time for Claude Code: it
reads no manifests, and instead renders one route row per event in a fixed,
eight-event catalog — it's the state table, the same one `install` writes,
that decides which handlers actually run for Claude Code, same as for the
other three engines:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/registration-dark.svg">
  <img alt="Registration: repo A's and repo B's hookyard.json manifests fold into one hookyard install pass, which writes into Codex's config.toml, Cursor's hooks.json, and Pi's two artifacts — a generated bridge extension file and an extensions[] entry in Pi's own settings.json — and records the installed handlers in hookyard's state table; a separate hookyard emit pass, reading no manifests, renders a fixed Claude event catalog that Nix places into Claude Code's --settings overlay." src="docs/diagrams/registration.svg">
</picture>

When a hook fires, `hookyard route` normalizes the payload, runs the matching
handlers, folds their verdicts and renders the answer for the calling engine:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/diagrams/routing-dark.svg">
  <img alt="Routing: Claude Code, Codex, Cursor, and Pi each decode their own native hook payload into a normalized envelope; the matching handlers run concurrently under one 4.5s deadline; their verdicts fold deny-wins; the result renders for the calling engine, including Pi's binary block-or-nothing verdict; and the event record is appended on every path." src="docs/diagrams/routing.svg">
</picture>

## Quick start

```
nix build .#default   # -> result/bin/hookyard
nix develop            # devShell with the Go toolchain and formatters
```

Write a manifest:

```json
{
  "handlers": [
    {
      "id": "block-secrets",
      "exec": "/home/you/bin/guard-secrets",
      "events": ["pre_tool"],
      "engines": ["claude-code", "codex", "cursor"],
      "match": ["Bash"],
      "timeout_ms": 2000
    }
  ]
}
```

A handler reads hookyard's envelope on stdin, with the engine's own payload
under `.native`, and, to object, prints a `hookSpecificOutput` with a
`permissionDecision`. Then:

```
hookyard validate --manifest hookyard.json
hookyard install  --manifest hookyard.json [--manifest ...]
hookyard emit     --engine claude-code --router-path <path> --state-dir <path> [--base <file>]
hookyard doctor
```

## Without Nix

Prebuilt binaries for Linux and macOS (amd64, arm64) are attached to each
[GitHub release](https://github.com/noamsto/hookyard/releases). Download the
archive, verify it against the release's `checksums.txt`, then extract:

```bash
os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m)
case $arch in x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; esac
base=https://github.com/noamsto/hookyard/releases/latest/download
f=hookyard_${os}_${arch}.tar.gz
curl -fsSLO "$base/$f" && curl -fsSLO "$base/checksums.txt"
grep " $f\$" checksums.txt | sha256sum -c -   # macOS: shasum -a 256 -c -
mkdir -p ~/.local/bin   # ensure this is on your PATH
tar -xzf "$f" -C ~/.local/bin hookyard
```

Or `go install github.com/noamsto/hookyard/cmd/hookyard@latest`.

The archive also holds `priors`, but it pins its helper tools (git, ssh,
ripgrep, betterleaks) at build time and refuses to run without them, so the
Nix build is the supported way to use it.

## With Nix

Take hookyard as a flake input and contribute manifests to its home-manager
module:

```nix
{
  inputs.hookyard.url = "github:noamsto/hookyard";

  # inside the home-manager configuration:
  imports = [ inputs.hookyard.homeModules.default ];
  programs.hookyard = {
    enable = true;
    manifests = [ ./hookyard.json ];
  };
}
```

Every module adds to the same `manifests` list, and hookyard's own module runs
the single `install` pass. Wire `programs.hookyard.claudeOverlay.merged` into
Claude Code's `--settings` overlay — it's a build-time `hookyard emit`
derivation, not something `manifests` reaches. Before relying on it, read
[yard mode in depth](docs/yard-mode.md#consumer-repos): it covers why a
consumer must never run its own `install`, the order for turning hookyard off,
and which destination files it refuses to write.

## The manifest

Each handler names its `events`, `engines`, an optional tool `match` and a
`timeout_ms` (capped at 4300ms). Handlers that return no verdict can run in the
`fire_and_forget` lane. The full field reference and the normalized event and
tool names are in [yard mode in depth](docs/yard-mode.md#manifest-fields).

## The event record

Every call through `hookyard route` appends one JSON line to
`~/.local/state/hookyard/stream/`, whatever the verdict, and keeps 14 days.
`doctor` tells you whether hooks are wired up right now; the record tells you
what actually happened.

### Watching it live

`hookyard serve [--port 7757]` opens a read-only view of the record on
`http://127.0.0.1:7757`. It binds loopback only and loads nothing from the
network. It has two views, and one filter bar applies to both.

**Filters are a drill path.** Six fields: engine, session, event, handler,
handler outcome, call verdict. Clicking a node in the flow graph, or one of
its decision counts (`2 deny`), drills into it; each value becomes a crumb in
the top bar (`all calls › handler outcome: deny › engine: codex`) in the order
you added it. A crumb steps back to its level, its `×` removes just that
value, Backspace pops the last level, the browser's back button walks the
path, and Esc or "clear" drops everything. Values within a field OR,
different fields AND; session is a free-text search at the end of the path,
and "+ filter" holds the add-pickers for values you'd rather pick from a
list. The path mirrors to the URL in order, so a drilled view is a shareable
link.

Engine, session, event and call verdict filter whole calls. Call verdict is
the call's consolidated verdict (`allow`/`ask`/`deny`/`abstain`/`suppressed`)
or its router status (`ok`/`error`/`timeout`) — never a handler's own
outcome. Handler and handler outcome instead filter one handler *run* within
a call (a "branch"): set together, they must hold on the same run, so
`handler=guards.deslop&outcome=deny` means deslop's own deny, not "deslop ran
and something else denied". `outcome=router-error` selects calls that never
reached fan-out. Handler outcomes used to also match `verdict=`; they no
longer do — use `outcome=` instead (e.g. `outcome=dispatched`).

A feed row is a call with at least one matching handler run. Under a handler
or handler-outcome filter, the row's matching handler chips are highlighted
and the rest dimmed. The flow graph draws only the matching branches — same
rule, same filter.

The chrome is one row, sized for a laptop screen: in the flow view the
graph takes the width (the day's counts stay in the feed view), and `f`
(or the corner button) is focus mode, which hides the chrome altogether.
Once you drill in, a details panel beside the graph describes the level
you're on: its outcome mix, the handlers carrying it (the engines, when
the level is one handler), each a click to drill further, and the latest
decisions on it with their words: the handler's message or advice, or,
for the handler whose outcome became the call's verdict, the call's
recorded reason (handler runs don't record their own reasons).

- **feed** — every call, newest first, live for today and paged for past days.
- **flow** — the pipeline as a decision Sankey, engine → event → handler →
  outcome. Engine and event count calls; handler and outcome count branches
  (one handler run), and the column headers say so. Band width is the
  square root of the count, with a floor for decisions (2 + log₂ n px), so a
  single deny is still a visible band while tens of thousands of abstains
  stay countable but quiet. A band's colour is the outcome it ends in:
  decisions (deny, ask, advise, allow, timeout, error, router error) are
  drawn loud, no-op traffic (abstain, dispatched, suppressed) quiet. The
  engine → event bands are split by each call's loudest outcome; each event
  is a fan-out gate — calls in on the left, handler runs out on the right,
  `×n` runs per call on its plate. The last hop is each handler's *own*
  outcome, not the call's consolidated verdict, so a deny shows which guard
  denied it. Calls with no handler, and router errors, pass through a
  dashed "∅ no handler" slot to their verdict or `router error`. A handler
  that ran but is no longer in the installed table is drawn dashed. When
  every band carries one outcome (say, filtered to deny), emphasis follows
  each band's share instead. On today the counts are the last 10 minutes
  of traffic (day files are UTC, so the window starts over at UTC
  midnight), each event and handler shows a per-minute sparkline, and each
  live call pulses: a dot enters its event, then fans out into one dot per
  handler run. A past day shows static whole-day totals.

  The graph pans and zooms: drag to pan, wheel (or pinch) to zoom at the
  cursor, `+` / `-` to zoom, `0` or the `fit` button to fit it to the panel.
  A zoomed view survives refreshes and group toggles; a fitted one re-fits
  on resize. On a narrow panel the graph is scaled down to fit, not scrolled.

  Handlers are grouped by id prefix (`guards.*`, `guards.pi.*`, `aeye-*`,
  `houston.*`); a folded group is one plate naming its top decider. Click
  it (or Enter on it) to open it: its members are drawn under a fold
  header, and clicking the header folds it again. A group holding a
  filtered handler is forced open — its header says "pinned" and does
  nothing — and under a handler or handler-outcome filter, small groups
  open on their own. A group you toggle by hand stays that way across live
  updates, day switches and other filter changes, but resets to the
  default (forced or auto) as soon as the handler or handler-outcome filter
  values change, so switching to a new filter never leaves a group
  collapsed that filter would otherwise open. Idle nodes (no traffic in the
  window) are hidden; "show idle" brings them back. The graph always fits
  the panel's width — no zoom or pan — and the panel grows taller when
  open groups need the room. Hovering a node highlights every path through
  it, labels read "subset / total", and a tooltip lists its exact outcomes,
  a group's members and what feeds it. Clicking a node filters by it —
  shift/ctrl-click adds it instead of replacing, and clicking an active
  node removes it.

![The default flow view: engines, events, handlers and outcomes, band width showing the last 10 minutes of traffic](docs/serve-flow.png)
![A handler group opened, hovering a handler to trace its paths](docs/serve-flow-grouped.png)
![Drilled into the deny outcome on a past day: the crumb in the top bar, the guards that denied, and the details panel with the latest denials and their reasons](docs/serve-flow-filtered.png)

**Building the flow view.** Its source lives in `internal/serve/web`
(plain TypeScript on d3-sankey, esbuild-bundled); the built output under
`internal/serve/assets/flow/` is a committed generated artefact, and the
`flow-bundle` nix check fails if it drifts from source. After changing
`web/src/`, rebuild from `internal/serve/web` with `npm ci && npm run
build`, and `npm test` for the model and geometry unit tests. `npm run e2e` drives a
real Chromium over CDP — set `CHROME=/path/to/chromium` if it isn't on
`PATH`.

### Session lifecycle for dashboards

The six canonical events carry no "the agent finished and is idle" concept, so
three lifecycle signals are routed under explicit engine-scoped names. Each
appends a normal record with `canonical_event: ""`; a subscriber keys on
`engine` + `native_event`:

| `engine` | `native_event` | when it fires |
| --- | --- | --- |
| `pi` | `agent_settled` | the whole pi run has settled — after retries, compaction retries and queued follow-ups — i.e. pi is idle and waiting on the human. Also fires on an aborted (Esc) run, unlike the per-turn `turn_end`. |
| `codex` | `SessionEnd` | the codex session ends. |
| `cursor` | `sessionEnd` | the cursor session ends. |

Every record also carries `engine`, `session_id`, `cwd`, `verdict` and
`router`, as every other event does. `codex:SessionEnd` sends no engine
discriminator on the wire, so it routes only in yard mode, where the config's
own `--registered-for` supplies the engine. See [hookyard.md §7](docs/design/hookyard.md)
and the fixtures README's [session-end payloads that are inferred, not
captured](docs/design/fixtures/hook-payloads/README.md#session-end-payloads-that-are-inferred-not-captured);
the codex and cursor payloads are inferred from their shipped builds, not
captured, and only the pi payload has a fixture.

## More

- [Yard mode in depth](docs/yard-mode.md): per-engine verdict rendering,
  consumer wiring, manifest reference.
- [Design doc](docs/design/hookyard.md): the design and the verification
  behind it.
- [Agent-state map](docs/agent-state-map.md): how hookyard's events and the
  houston, tmux-og and dispatcher states map onto each other.
- [Captured hook payloads](docs/design/fixtures/hook-payloads/) for all four
  engines.

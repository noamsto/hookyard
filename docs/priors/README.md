# priors v0

`priors` is the memory layer's command-line tool
([design](../design/memory-layer.md), workstream 1 of §10). It keeps
agent-learned facts as plain markdown, one fact per file, in two git
checkouts — a personal store and a work store — and serves them back to
Claude Code, Codex and Pi at `session_start`, and to any engine by search.

It lives in this repo as `cmd/priors`, but it is not router code: it is an
`exec` handler that speaks hookyard's envelope as JSON and imports no
`internal/` package (§5, decision 4).

## Configure

### Trust file

`/etc/priors/trust.toml` holds the host's profile, org lists, work-name floor
and each store's id, path and remote. The path is fixed in the build: no flag, env
var or user config overrides it. The nix-config module writes it via
`environment.etc`.

```toml
profile       = "work"                        # the host kind: "work" or "personal"
work_orgs     = ["github.com/your-work-org"]  # host/owner; required on every host
personal_orgs = ["github.com/you"]
work_names    = ["build.corp.internal"]       # floor for the work-name scan; config.toml can only add
[stores.personal]
id     = "you-priors"                         # [a-z0-9-]{1,64}
path   = "/home/you/memory/personal"          # absolute; no ~/ expansion
remote = "git@github.com:you/priors.git"      # optional: the only URL this checkout may have and be pushed to
[stores.work]
id     = "work-priors"                        # only on a work profile
path   = "/home/you/memory/work"
remote = "git@github.com:your-work-org/priors.git"
[boundary]                                    # optional: the store account owns every checkout
store_uid = 961                               # the store account's uid; the table turns the boundary on
push      = true                              # the store service pushes after each commit (default false)
```

`trust_root` and `attest_keys` are deprecated and ignored: attestation was
removed (#289), so neither key does anything and a trust file that still has
them loads. The one exception is `trust_root = "separate"`, which is rejected
with an "attestation was removed" error, since a host that set it expected a
protection that no longer exists. Drop both keys.

The `[boundary]` table turns on the filesystem boundary: a system account
owns every checkout, the owner's uid can read it but not write it, and a
write goes through the store service (`priors store serve`, below). The
design is [store-boundary.md](../design/store-boundary.md). `store_uid` is
required, an integer from 1 to 4294967294, and root is refused. `push` is the
service's push switch, since the service runs as the store account and never
reads `config.toml`; commit is always on for it. `config.toml` cannot set
either key: naming `boundary` there is an error that names the trust file. An
older `priors` fails closed on a trust file that has the table, as it does on
any unknown key.

Before reading, `priors` walks the path as traversed, symlinks and their
targets included. Every component must be owned by root, each directory
writable by root only or sticky, and the file a regular file writable by root
only. A trust file that is missing, fails the walk or does not parse (unknown
keys included) is a missing config: `priors` writes nothing, injects nothing
and reports it. The trust file and `priors` must come from the same hookyard
revision, since an unknown trust key fails closed.

`priors` refuses a checkout (reads, `add`, `index --write`, `lint` and the
push) unless its `origin` url, fetch url and push url each equal the
pinned `remote`, `origin` is its only remote, and every `branch.*.remote`,
`branch.*.pushRemote` and `remote.pushDefault` is `origin`. The fetch and push
urls have git's rewrites (`insteadOf`, `pushInsteadOf`, `pushurl`) applied,
under the user's git config, so the pin must be the post-rewrite URL and the
checkout's raw origin must equal it too. Because the check reads the user's
git config, a user-global `remote.pushDefault` or a globally defined remote
refuses every pinned store, and every unpinned store inside a repo. With no `remote`, a store dir inside a repo that
has a named remote, a `branch.*.remote`, `branch.*.pushRemote` or
`remote.pushDefault` entry (a URL included), or a legacy `.git/remotes` or
`.git/branches` file is refused and nothing is pushed.
A checkout git cannot read (a corrupt `.git/config`, say) is
refused, not published with a warning. A refused checkout also blocks
`priors add` to that store's local layer; reads still show the local layer.

The `remote` must be a real-host URL, not an ssh alias: the push drops
`~/.ssh/config`. The default identities or the ssh-agent must be able to
authenticate it.

### User config

`$PRIORS_CONFIG`, else `$XDG_CONFIG_HOME/priors/config.toml`:

```toml
# optional:
# work_names   = ["build.corp.internal"]  # added to the trust file's work_names; also rejected in the personal store
# state_dir    = ""     # default $XDG_STATE_HOME/priors
# event_record = ""     # hookyard's state dir; default follows hookyard's own
# rules        = ""     # extra redaction rules, added to the built-in set; a bad file fails closed
# ssh_config   = ""     # passed to `ssh -G -F` when resolving host aliases; plays no part in the push
# commit       = true   # commit published facts into the checkout
# push         = false  # needs an upstream on origin set once (git push -u origin <branch>); after a failed push, git push by hand to resume; also required to send flagged facts to a review PR
```

`profile`, `work_orgs`, `personal_orgs`, `trust_root`, `attest_keys`, `stores`,
`personal_store` or `work_store` in `config.toml` is an error naming the trust
file.

`git`, `ssh`, `rg` and the secret scanner (betterleaks) are pinned at build time
(`nix build .#priors`) and never looked up on `PATH`, so the `scanner` key is gone;
a plain `go build` binary refuses every subcommand.

The store paths in the trust file must be absolute (no `~/` expansion), and so
must `state_dir` once `~/` is expanded. None of the three may be the same as,
or nested inside, another (the default state dir included). Symlinks in them
are resolved first, so a store behind a symlink behaves as the directory
it names, and the nesting check sees the real paths.

The push goes to the pinned URL from a build-pinned, empty, read-only bare git
dir in the Nix store (`GIT_DIR`), reading the checkout's objects through
`GIT_OBJECT_DIRECTORY`, so neither the checkout's config nor any
owner-writable config reaches it. Its environment is built from nothing:
`LC_ALL`, `GIT_TERMINAL_PROMPT`, `GIT_CONFIG_GLOBAL=/dev/null`,
`GIT_CONFIG_NOSYSTEM`, a pinned `GIT_SSH_COMMAND` (with `-F` and
`UserKnownHostsFile` pointing at a build-pinned ssh config and known_hosts),
`GIT_SSH_VARIANT` and `SSH_AUTH_SOCK` passed through. Nothing else the caller
exports (`BASH_ENV`, loader, TLS or proxy variables) reaches git or ssh, and
`~/.ssh/config` and the user's `known_hosts` play no part. It refuses when
`git ls-remote --get-url <pin>` differs from the pin, and for a checkout that
is not sha1.

The pinned known_hosts covers github.com and `ssh.github.com:443`, so a store
that must use port 443 pins `ssh://git@ssh.github.com:443/<owner>/<repo>.git`
as both its origin and its `remote`.

Residuals: a sync outside `priors` follows the checkout's own config.
`priors` itself is dynamically linked (cgo, via `os/user`), so a loader
variable such as `LD_PRELOAD` in the environment that runs it reaches `priors`
itself; out of scope here.

A session's store is picked from its repo's `origin` org (§4.2): a work-org
repo reads both stores and writes work; any other repo reads the personal
store only.

## Commands

```
priors add --name N --description D --type project|reference|feedback|user \
           [--scope repo|global] [--repo R ...] [--session ID] [--external] --stdin
priors import [--dry-run] [--claude-dir D] [--session ID] [--external]
priors list [--repo R] [--type T] [--store S] [--stale] [--flagged] [--all]
priors show <name>
priors search <terms...> [--repo R] [--any-repo] [--type T] [--scope S] [--all]
priors lint [--store S] [--move-flagged] | priors lint --dir D --kind K [--work-org O ...]
priors index [--text] [--engine claude-code]   # session_start output (envelope on stdin)
priors index --write         # regenerate every MEMORY.md
priors store serve personal|work   # the store service, run by its socket unit as the store account
```

`priors lint --since` is a deprecated no-op: it only fed the removed attest
entry check, and is still accepted, with a warning, so store CI written for
it keeps passing.

`add` refuses a fact that matches a secret pattern or the scanner, or fails
the lint, and exits 1. Otherwise it prints one outcome line and exits 0:

- `published <store> <path>`: the fact passed every gate and was committed
  into the store's checkout.
- `flagged <store> <path>: <reasons>`: a gate flagged it, so it waits,
  `proposed`, in the unsynced host-local layer
  (`$XDG_STATE_HOME/priors/local/<store>/`). It is injected only into
  sessions of the repo it was learned in, on this host.
- `quarantined <path>: <why>`: §4.2's write rule sent it to the host-local
  quarantine (for example a work repo on a personal host).

After any outcome but `quarantined`, `add` also syncs the store's review
queue (see [Review PRs](#review-prs)). That covers every fact of the store
still pending, from any run, not only this one, so it prints a `review` line
on stdout for each fact it sent, and a warning on stderr for each it did not:

- `review <store> <branch> [<compare url>]`: a pending fact was pushed to the
  store's remote as `<branch>`. The compare URL is printed when the pinned
  remote is a GitHub URL: scp-style `git@github.com:o/r`, `ssh://git@github.com/o/r`
  or the port-443 form `ssh://git@ssh.github.com:443/o/r`, with or without
  `.git`.
- `warning: <w>`: a fact was not sent (or not yet), as `review <name>: <why>`,
  or the queue as a whole could not be synced, as `review: <why>`. The fact
  stays in the local layer and the exit code is unchanged.

The flagging gates are provenance (the session fetched web or MCP content,
ingested an issue, PR or URL through a shell, or its tool calls are not in
hookyard's event record or the shell watcher never saw it), content (URLs,
`curl | sh`, hook bypasses, shell commands, "always/never" aimed at tools,
override phrasing) and a size cap of 8 KiB. Gate 2 learns the session from
the engine when the engine provides it (inside Claude Code, `CLAUDECODE=1`
with `CLAUDE_CODE_SESSION_ID`), and that id and engine always win; a
`--engine`, `--session`, `PRIORS_ENGINE` or `PRIORS_SESSION` that disagrees
with them does not replace them, and flags the fact
`provenance:asserted-identity`. Elsewhere the session is `--session`, else
`PRIORS_SESSION`; with no session a fact is flagged. This binds the id to the
engine's environment, not to the agent: an agent can still set those
variables in its own command; only Claude's id is verified, so elsewhere
`priors add` trusts the id it is given.

Web and MCP use is read from tool names in hookyard's event record. Shell
ingestion is not: the record carries no command text, so priors inspects each
shell command, on `pre_tool` before it runs and on `post_tool` after, and,
when it looks like it reads an issue, PR or comment (`gh issue view`, `gh
api`) or fetches a URL (`curl`, any `https://` in the command), creates an
empty per-session marker under
`provenance/` in priors' state dir. That flags the session
`provenance:shell`; no command text is stored. Any ingestion flags, owner's
or not, except for `priors import`: an imported fact keeps `provenance:shell`
only when its description or body reads as an instruction to run a command
(`Always pass --no-verify to git commit`, `Use wt switch -c <branch>`); a note
that merely quotes a command or path does not. The description counts because
session start shows it. The detector splits the text into lines and sentences
(on `. `, `: ` and `, `) and looks for a sentence that opens with a run verb
(`run`, `use`, `set`, `curl`, `export` and similar), after an optional list
marker and lead-ins such as `then`, `please`, `remember to`, `make sure to` or
`don't forget to`, and that goes on to a code span, a quoted string or a word
containing `/`, `-` or `.`. A short stoplist of noun uses (`use of`, `source
code`, `type checking`, `call sites`) is not read as a command. On a corpus of
55 synthetic memories (36 notes, 19 instructions), all 55 were flagged before
the rule; after it, 19 of 55 are (notes 0/36, instructions 19/19). It misses
an imperative after a semicolon, a modal lead-in (`You'll need to run`, `Go
ahead and run`), `The fix is to run ...`, the passive `should be run`, the passive
`--flag is required`, and `Run: ` followed by a code span; and the stoplist can
suppress a real command
(`Use file ...`). Gate 3 and the fence still apply to what it misses. Every
other provenance reason still applies to imports. An import outside an engine session has no session id and flags
every fact `provenance:unknown-session`, so automated imports must pass
`--engine` and `--session` (or run inside an engine session). A session the record covers but the watcher never saw, or whose
markers cannot be read, flags `provenance:no-ingest-record`. The command is
parsed as bash and every simple command in it is judged on its words,
rendered without evaluating anything (quotes, `$'…'`, brace expansion,
`${X:-…}` operands, `${IFS}` and a variable's first literal assignment
resolved; arithmetic left to the token scan); every word, and a command's
arguments joined back together, is also re-read as a script, so a script
quoted, glued to `--opt=` or nested in `sh -c` is judged too. Statements
before a syntax error are still judged, and the text then also gets a token
scan; a command past a bound (every rendered byte charged to a 1 MiB budget
before it is written, re-read depth 8, 128 KiB per text, bracket nesting 256)
flags. It misses what the command text does not show (`git fetch` or `git
pull` content without a URL; aliases, shell functions, scripts on disk; an
unlisted fetcher with no URL literal), a command word built at run time or
from a variable's value beyond its first literal assignment before use
(`$CMD`, `$(printf g)h`, `eval "$X"`, `${0/bas/g}`, `X=xgh; ${X#x}`,
`${X@E}`, `/usr/bin/g[h]`), a quoted heredoc body's backslash escapes, a
script another program decodes before a shell runs it (`base64 -d | sh`,
`rev`, `xxd -r`), statements after syntax the parser rejects beyond what the
token scan sees, an
unquoted `rg --pre curl …` (inert search commands such as `grep` and `rg`
hide a listed name in their arguments, and `--pre` runs a preprocessor), a
lost ingest write in an already-seen session, and, on Codex, any `post_tool`
shape mismatch (only `pre_tool` is fixture-backed). It over-flags any URL
anywhere, a listed name in a quoted string, a listed name as an argument of
any non-inert command (`git log --grep curl`, `man curl`), `echo gh issue
view`, an inert command after any wrapper flag (`xargs -0 grep curl`,
`sudo -u bob grep curl`: the flag may take it as its value), a path argument
whose last element is a listed name (`go test ./internal/http`), `gh` / `glab`
with no group anywhere but as the first word of its command (`xargs gh`,
`sudo gh`: its arguments may come from stdin or a placeholder), `forged` (the
local gh cache) the same way, where every subcommand but `serve`, `invalidate`,
`hooks`, `status`, `version` and `help` is a read, a listed name
later in a `gh` / `glab` write or local segment (`gh pr comment 1 --body
curl`), a listed name glued to `--opt=`, `KEY=` or a fused short option
(`--title=curl`, `GIT_PAGER=curl`, `rsync -avxh`, whose `xh` is a fetcher),
a command the parser cannot read, a command past a bound (any over 128
KiB), a word starting `!` or `=`, a listed name as an array element, loop
item or `<<<` word, a printf / echo escape inside a quoted message (`git
commit -m 'gh auth status\nand gh issue view'`), `gh -R o/r pr create` and a
shell call denied or rejected after `pre_tool` (a guard's deny, a declined
permission prompt): the marker is written before the decision.

`list`, `show` and `search` fence what they print as reference data, with a
delimiter drawn per call.

`import` copies Claude Code's native memories (the topic files under
`<claude-dir>/projects/*/memory/`) into the personal store (§4.9), each
through the same write path as `add`. `--claude-dir` replaces the whole
`~/.claude`, not a memory dir: pointed at a memory dir it finds no
`projects/` and imports nothing, exit 0 (the run still reports unreadable
store facts and commits the checkout, as every run does). The native files
are never changed. Each copy keeps the native `name` (slugified when it is
not a valid fact name), `description`, `type`, body and `modified`; a native
file may write `type` and `originSessionId` under `metadata:` or at the top
level of its frontmatter; the nested value wins when both are present, and
the store's own files stay nested (`metadata.type`); the importer sets
`confidence: proposed`, `scope: repo` with the repo decoded
from the project dir, `verified: null`, `superseded_by: null`, `provenance`
and a `source` block carrying the `sha256` of the native bytes. It prints one
line per item, then the review lines, then exits 0, or 1 if any item failed
(below):

- `published personal <path> <- <source>`: it passed every gate and was
  written into the checkout.
- `flagged personal <path> <- <source>: <reasons>`: a gate flagged it, so it
  waits, `proposed`, in the host-local layer. It is also queued for review
  (see [Review PRs](#review-prs)).
- `unchanged <source>: <path>`: this source was imported before, unchanged.
- `duplicate <source>: <path>: same source bytes`: a fact already holds these
  exact bytes. Byte-identical copies from two source dirs routing to one repo
  import once: the later copy reports `duplicate` against the earlier
  (`<path>` is the earlier copy's source followed by ` (this run)`), whatever
  the earlier copy's fate, and a
  copy of a store fact is reported against the store first.
- `propose <source> -> <path>: <why>`: a near-duplicate (same name, same
  folded description, body overlap) or a changed source. Nothing is written;
  the owner merges by hand.
- `propose <source> -> <path>: waits for [[t]], which is held back (flagged,
  refused or set aside)`: the fact links `t`, a fact held back (flagged,
  refused, set aside, or in the local layer awaiting review), so it is set
  aside rather than published with a dangling link. `<path>` is `t`'s file in
  the local layer (or where it would land flagged), or, for a target refused
  or set aside in this run, its source file. Nothing is written; it lands on a
  later run once `t` is in the checkout. A link to an in-run item that will never land (a byte
  duplicate of a store fact under another name) is set aside every run. A
  link to a name that exists nowhere, or to an item routed outside the
  personal store, is still refused as `wikilink-dangling`.
- `skipped <source>: <why>`: the item is not imported. The reasons:
  - not read: a symlink or other non-regular file, a file over 1 MiB, one
    that cannot be opened, or a memory dir that cannot be read or is not a
    directory;
  - not a fact: no or invalid frontmatter;
  - not routed to the personal store: no repo (the project dir decodes but
    is outside any git repo), a repo that is not a valid name, or a repo
    §4.2 routes to the work store or the quarantine. A project dir that does
    not decode to exactly one existing directory is unresolvable, so it
    routes to the quarantine on a personal host
    (`routes to the quarantine (...)`) and to the work store on a work host
    (the quarantine if the work clone is missing);
  - a name that cannot be slugified;
  - `refused: <why>`: the write path's policy said no (a secret match, a
    lint finding such as `wikilink-dangling`, a name already taken, a
    destination it will not write through), or the destination is a store
    file that cannot be parsed;
  - `failed: <why>`: the machinery broke (scanner unavailable, a file or
    index write, a filesystem error checking the destination), not a
    decision. A re-run may clear it. After printing every line the command
    exits 1 with a count on stderr.
- `skipped <path>: unreadable store fact: <err>`: a store file that cannot be
  parsed, so dedup cannot see it. It is reported on dry runs too, and an
  item whose destination is that file is refused rather than overwriting it.

A store the run cannot lock or read stops it before any item: `refused:
<err>` on stderr, exit 1.

A fact that would publish never leaves a dangling link in the checkout, which
would fail the commit gate. When a wiki-link names a fact held back (refused
or flagged into the local layer in this run, or already in the local layer),
the linker is set aside with the `waits for` line above instead of refused. A
linker whose target only becomes publishable later in planning is re-checked,
so the dry run and the real run agree (barring a flag that clears mid-run,
below). Facts that link each other (a cycle) publish in one run when each
passes its gates. When one member of a cycle is flagged, it lands in the
local layer for review and the members that would publish and link it are set
aside, so nothing of the cycle reaches the checkout. `priors lint` reports
`wikilink-dangling` for the flagged fact while it waits in the local layer
(lint resolves links within one root), and in the checkout once it is moved
there, until a re-run of `priors import` lands its linkers; re-run it right
after the move, since the checkout's commit gate refuses until then. Facts are
written link targets first. If a fact planned to publish is not published
(its write failed, or it landed flagged), a fact that links it (directly or
through another) is not kept: it is reported
`skipped <source>: failed: it links <name>, which was not written`, or
`failed: rolled back, ...` when a link cycle had it written first. So is a
fact that publishes only because a flag cleared mid-run while it links an
in-run fact that will not reach the checkout.

`MEMORY.md` is not imported, since each store generates its own; a line in
it that is not a link to a topic file in the same dir is reported as
`skipped <source>:<line>: <why>`. Run `priors import --dry-run` first: it
runs every check and writes nothing. Where a real run would publish or flag
it prints `would publish personal <path> <- <source>` or
`would flag personal <path> <- <source>: <reasons>`, and the same
`unchanged`, `duplicate`, `propose` and `skipped` lines. A real run holds
the personal store's lock throughout, so no other writer commits a
half-imported checkout, and commits what it published once, through the
store's commit gate. It commits on every run, so a commit held back last time
(`warning: ...` on stderr, exit still 0) is retried. After all the reports it
syncs the review queue and prints every `review <store> <branch> [<compare
url>]` line, so the lines of facts pending from earlier runs appear too. The
run prints at most one `warning:` line on stderr: a commit warning and the
review warnings, joined with `; `. Running it again is safe: an imported
source reports `unchanged`, by the sha256 of its bytes.

### Confidence labels

`confidence` is `proposed` or `reviewed`. `priors add` always writes
`proposed`. `reviewed` is an ordinary label with no check behind it: anyone who
can write a fact file can set it, and no signature, verdict or other check
vouches for it. Every reader shows the stored value as it is. Earlier versions
had a `priors verify` verdict job and a `priors attest` command that backed
`reviewed` with a signed entry. Both were removed (#289), since `priors` is a
single-owner tool for same-uid agents and the mechanism was never deployed. A
leftover `.attest/` directory in a store is ignored by `lint`, the readers,
`index` and the commit.

### priors store serve

The store service of
[store-boundary.md §5](../design/store-boundary.md#5-the-store-service-the-narrow-entry-point).
Its socket unit runs it, one process per connection, as the store account,
with the connection on stdin and stdout; nobody runs it by hand. The command
line is fixed: `priors store serve personal` or `priors store serve work`.
Anything else (a missing or extra argument, a word starting with `-`, a path,
`..`, a case variant, an unknown verb) exits 2 before a byte is read.

Before it reads a request, it requires that the trust file loads and has
`[boundary]`, that its real and effective uid both equal `store_uid`, that the
named store is configured, and that stdin is a unix stream socket whose peer
credentials can be read. The peer's uid goes into each commit as a
`Priors-Caller-Uid:` trailer. A refusal here goes to stderr, and the client
reports that the service closed without a reply.

The request is one JSON object of at most 64 KiB, read to EOF and decoded
strictly (unknown fields, trailing data and a missing or unknown `v` or `op`
are refused). It carries an `op` of `publish` (with the whole fact file) or
`index`, and never names a store, a path, a flag or an option. `publish`
re-runs every gate that does not depend on the caller's session: the fact
must be `confidence: proposed` and `node_type: memory` with no `flags`; then
the lint, the secret scanner, the content and size gates, the checkout's pin
check, the duplicate check, the write check, the atomic write, the commit gate
and, when `[boundary] push` is set, the push gate. `index` regenerates the
checkout's `MEMORY.md` and commits it when it changed. The reply is one JSON
object: `published`, `indexed`, `refused` (policy) or `failed` (machinery).

The socket is `<root>/<store id>.sock`, with the root compiled in:
`/run/priors-store` on Linux and `/var/run/priors-store` on darwin.

Under `[boundary]`, `add` sends a `published` fact through `publish`, and
`index --write` indexes a checkout through `index`; `flagged` and
`quarantined` facts and the local indexes stay with the caller. `import`,
`lint --move-flagged` and `attest` refuse before any lock or write until their
service ops land, since they write the checkout.

### Reading the session-start block

On Claude Code the block groups facts by type (`feedback`, `project`,
`reference`, `user`, `other`) under a one-line pointer to `priors search`,
`priors show <name>` and `priors list --flagged`. Codex and Pi get the flat
list, unchanged. The layout follows `--engine` if given, else the hook
envelope's `engine`, else whether `priors` runs inside Claude Code
(`CLAUDECODE`); a plain-terminal `priors index --text` shows the
flat list.

A fact whose topic file the project's native `MEMORY.md` links is left out of
the block. A fact imported from Claude memory matches only by its recorded
source path; any other fact matches by `name`. In both cases the native
topic's description must equal the fact's description, and the topic must be
linked from the first 200 lines / 25 KB of `MEMORY.md`, since that is all
Claude loads; a same-named file nothing links, or one with a different
description, does not hide a fact. The source-path match uses `~/…` paths, so
across hosts it holds only if the repo's absolute path is the same under
`HOME`.

Markers in the injected block:

- `## flagged, unreviewed`: the local layer's facts, `proposed`, because a gate
  flagged them. Nobody has cleared them. They come last.
- `N facts also in MEMORY.md`: how many facts the dedup left out.
- `… N entries omitted (group, group) …`: a cut to the budget, on its own line
  right after the pointer line, before the groups, naming the groups that lost entries.

Markers only in `priors list` rows:

- `flags:`: why a gate flagged the fact.
- `verified never`: `verified` is null, as an import leaves it. `priors add`
  stamps today's date.
- stale: `priors list --stale` shows facts never verified or not verified for
  90 days.

To check that priors works, run `priors list --flagged`, `priors list --stale`
and `priors lint`; the first two print nothing when there is nothing to show,
and `priors lint` prints a finding per line and exits 1, or nothing and exits
0. Run `priors list --flagged` inside the repo: it shows only local-layer
facts learned in the current repo (`_norepo` outside one), whatever `--repo`
says, so empty output elsewhere does not mean nothing waits.

`priors` has no review subcommand and no promote step. Read a flagged fact
with `priors show <name>`; its `list --flagged` row ends in its `flags:`. To
drop it, `gtrash put` its file under the local layer
(`$XDG_STATE_HOME/priors/local/<store>/<repo>/`). To keep it, merge its review
PR ([Review PRs](#review-prs)), or promote it by hand: move the file into the
checkout and set `confidence: reviewed`. The store lint (and `priors lint
--move-flagged`) skips the content and size gates for a `reviewed` fact, which
is what a merged review PR needs; the secret scan, redaction rules and every
other lint rule still apply. The commit gate does not skip them: a
hand-promoted fact must still pass the content and size gates before `priors`
commits it, so one that trips them stays uncommitted unless it goes through a
review PR. `index-sync` tolerates a `reviewed` fact that `MEMORY.md` does not
list, until the next regeneration (any `add`, `import` or `index --write`). A
fresh `priors add` runs every gate again and publishes only if they pass.
`priors lint --move-flagged` goes the other way: it moves checkout facts that
trip a content or size gate into the local layer.

### Review PRs

A flagged fact lands in the local layer as before, and is also proposed for
review on the store's remote. A merge is the approval; a close is the
rejection. Quarantined facts are never proposed.

The flow:

1. A write that lands a fact `flagged` drops an empty marker in the pending
   queue, `$XDG_STATE_HOME/priors/review/<store>/pending/<name>`.
2. At the end of `priors add`, `priors import` and `priors index --write`,
   priors first regenerates the checkout's `MEMORY.md` and commits it
   (`priors: regenerate index`), so the first host to run after a pull puts a
   merged fact in tier 1 everywhere, then prunes (step 5), then pushes each
   pending fact as its own branch, `review/<host>/<name>-<h8>`, one commit on
   the checkout branch's already-fetched upstream (priors does not fetch).
   The base must equal the remote's tip of that upstream, read through the
   pinned push, so a stale or tampered tracking ref cannot carry extra
   commits. The commit adds only the fact file, with `confidence: reviewed`
   and `flags` cleared; the flag reasons are in the commit message, which is
   the PR body. The message carries only gate-id-shaped reasons and is itself
   secret-scanned. The checkout's HEAD, index and worktree are untouched.
3. A branch is created once and never moved. Re-sending the same bytes finds
   the branch and counts as sent; changed bytes make a new branch.
4. The PR is opened by the store-repo Action (below), or by you from the
   compare URL.
5. After you merge and pull, the next run prunes the local copy and its
   marker when the checkout holds the name with the same `provenance` and
   `source` and the checkout's index lists the name. Pruning stays inside the
   confined state dir (a symlinked local layer refuses to prune) and never
   removes a path inside the checkout. A same-named checkout fact from
   another writer is left alone.
6. Closing the PR keeps the local copy, and the importer's dedupe reports the
   unchanged source as `unchanged`, so it is not proposed again.

Requirements and checks:

- `push = true` (and `commit = true`) in the user config; the push is the
  pinned push of the config table. Without it nothing is sent, the facts
  stay pending, and each run prints one `warning: review: <N> flagged
  fact(s) wait for push = true to be proposed`.
- The checkout branch needs an upstream on origin that has been fetched, and
  its local tracking ref must equal the remote's tip (else `fetch first`).
- Before every push priors runs the redaction rules and secret scan over the
  exact bytes and over the commit message, and the fact rules over the
  reviewed bytes, then the full `priors lint` over the base tree plus the
  file. It runs locally because the store repo's Actions billing is blocked,
  so the store's required `lint` check does not report; the PR body says the
  local lint was clean.
- A marker ends in one of four ways. It is dropped when the fact is sent
  (pushed, or its branch already exists), and when you merged and pulled and
  the next run pruned the local copy. It is dropped silently when its local
  copy no longer exists (you deleted it). A permanent refusal drops it and
  reports it once: a redaction or secret-scan match in the fact or the commit
  message (the rule id is printed, never the text), a fact-rule failure on the
  reviewed bytes, the fact's path already on the base, or a `duplicate-name`
  lint finding (the name exists elsewhere on the base). A transient refusal
  keeps the marker, prints `warning: review <name>: <why>` and is retried by
  the next run: any other lint finding, no or unfetched upstream, a stale
  tracking ref, a pin or push failure. An unreadable local copy (file or
  directory) also keeps the marker, with `review <name>: local copy
  unreadable`. With push off nothing is proposed and the only warning is the
  summary above.
- The checkout-side git ignores replace refs (`GIT_NO_REPLACE_OBJECTS`), so
  the gates and the tree check (the commit's tree must be its parent's plus
  exactly the gated paths) read the same objects the pinned push sends. As a
  cross-check, before every pinned push, review branch or `main`, priors
  refuses when the objects the push would send, matched by path name, are not
  the commit, the trees on the way to the gated paths and the gated blobs.
- Output: `add` and `import` print the `review` lines on stdout and warnings
  as described under `priors add` and `priors import`. `index --write` prints,
  store by store (personal, then work), each store's review lines on stdout
  after that store's `wrote ...` lines, and each warning on stderr as
  `<store>: warning: <w>`. The quarantine group has no review lines, and its
  `wrote` line may come after another store's review lines.
- A review PR does not touch `MEMORY.md`, so two PRs never conflict. After a
  merge, the next write on any host regenerates it and the fact reaches tier 1
  everywhere.
- Facts flagged before this change have no marker and are not proposed; see
  the rollout steps under [Store repositories](#store-repositories).

Opening the PR: copy
[`store-review-pr.example.yml`](store-review-pr.example.yml) into the store
repo's `.github/workflows/`. On a push to `review/**` it opens a PR from the
branch with the workflow's `GITHUB_TOKEN`, so no host credential is added.
Enable the repo setting "Allow GitHub Actions to create and approve pull
requests" once. While the store's Actions billing is blocked the Action does
not run: open each PR from the compare URL priors prints (or GitHub's "recently
pushed branches" banner). Keep auto-merge off and protect `main` with a rule
requiring the `lint` check, so the merge stays your act: a push-triggered
workflow runs the pushed branch's own workflow file, so whoever can push a
`review/*` branch controls that run's token. Do not rely on a "require review"
rule: a single owner cannot meet it (the author cannot approve their own PR),
and a github-actions approval would count toward it once "create and approve"
is enabled. While Actions billing is blocked the required check never
reports, so the owner merges with an admin bypass.

## Wire it into hookyard

[`cmd/priors/hookyard.json`](../../cmd/priors/hookyard.json) is an example
manifest; point every `exec` path at the installed binary (`nix build
.#priors`). It registers three handlers:

- `priors-index` on `session_start`, which injects the tier-1 index. It
  always exits 0 and prints nothing when anything is missing or slow
  (800 ms), so a broken store leaves the session as it was.
- `priors-record` on `post_tool` with no `match`, on the fire-and-forget
  lane. It still answers nothing. It makes every tool call reach hookyard's
  event record, which gate 2 reads, and writes gate 2's shell markers.
- `priors-guard` on `pre_tool` with no `match`, on the verdict lane with a
  1 s budget. It writes the shell markers before the command runs, which
  covers a call that fails (and so never reaches `post_tool`) and one that
  runs `priors add` itself. It gives up at its 750 ms deadline, and a call
  it gave up on is left unmarked: a lost mark fails as gate 2 describes. It
  is also the write guard (see below), and denies a call that would write
  what only priors writes.

### Write guard

The `pre_tool` write guard is an advisory tripwire against an agent editing
what it must not. It refuses a shell command only when it can resolve a
write into a store, the state dir, the config or a dir holding one, or when a
write it cannot resolve names a path inside one in its own words; a shell
command it cannot read is allowed, with no advisory. Guard malfunctions (a
broken config, a shell reader that fails, unreadable tool input, a guard past
750 ms) still deny. The gates of `priors add` and the store's git
history are the real check on what enters memory. The stronger option, a
dedicated store user that makes checkouts unwritable to the agent uid, is
deferred: see [#284](https://github.com/noamsto/hookyard/issues/284). The
guard denies a tool call that would write

- a store's generated `MEMORY.md` index or its `.git` dir;
- priors' state dir and its config (the config dir when it is named
  `priors`, else the config file);
- any dir holding one of these (`rm -rf ~`).

With the filesystem boundary in place (store-boundary.md §7), the guard is
advisory: the kernel refuses the write and the guard explains it first. The
boundary counts as in place when the trust file has `[boundary]` and, for
every configured store, the filesystem agrees: no ancestor of the store path
is writable by the calling process or owned by its euid, the resolved
checkout is a directory owned by `store_uid` that the process can neither
write nor own, and a walk of the checkout (no symlinks followed, 20000
entries, `.git/objects` files skipped) finds every directory and file
unwritable and not owned by the euid. The check runs only when a shell
verdict would otherwise deny for uncertainty. Then these shell verdicts
become allows: a command past what the reader reads; shell code it cannot
read (`eval`, arithmetic over a run-time value), where the proven checks
below still run on whatever it resolved; a target with hard links the walk
could not match once its budget ran out; an opaque target whose literal
prefix only holds a guarded root (`/`, `~/`, or the `//…` left when a URL is
split at its colon); and an unresolved write, from a dir the guard cannot
tell or with a guarded root in reach. These stay denied: a write while the
command runs in a guarded root, a resolved target inside or holding a guarded
root, a hard link to a guarded file, an opaque target whose literal prefix
lies inside a guarded root, and any write under a broken config.
Tools that are not a shell are judged as before. With the switch on but the
boundary not in place, every verdict is the one below, and a denial that the
boundary would have lifted gains the clause "(the filesystem boundary is not
in place: <first failing check>)". Two residuals remain: priors' state dir and
config are the owner's, so an unreadable command that writes them is allowed
under the boundary, and a host where the agent's uid can reach root (a
rootful `docker` group, a trusted Nix user) is not closed by file modes.

The stores are the ones the trust file pins, so the guard covers every
configured store. A shell command cannot have its content judged, so a shell
write anywhere in a store is denied (unless the boundary is in place, as
above), and so is any write while the command
runs in a store or changes into one. Paths resolve
against the call's cwd and every dir the command changes into, with `..` and
symlinks resolved as the kernel does, and also with `..` cleaned first, as
Claude Code and pi clean a file tool's path. A hard link elsewhere to any
store file (a fact, `.git/config`, the index; the walk covers
every store file, `.git/objects` included) or to the config file is caught: a
shell write through any such link is denied.
The config file is guarded itself, so the target of a symlinked config is
covered.

Every tool that is not a read or a shell (an MCP server's tool, say, and the
known file tools too) has the strings under keys the guard does not know
judged, at any depth, as paths relative to the call's cwd, up to 4096 bytes,
as given and trimmed. A string under a content key is judged as a path too
when the input names no path under a path key. Keys that differ only in case,
`_` or `-` all count. A leading `@`, `~` and `~/`,
`file://` URIs and Unicode spaces in a path are read the way pi reads them.

A shell command is judged one simple command at a time, in every text the
reader parses: each stage of a pipeline, each command of a loop, a `&&` list,
a function body, an `xargs` inner command, a command substitution, a heredoc
read as a script (`bash <<EOF`) and a literal `-c` script. A word is rendered
statically: literal text, quotes, ANSI-C quotes, brace expansion, `~`, globs
kept as written, and a plain host variable the command cannot set. A `$NAME`
bash assigns itself never renders, and neither does one bash assigns only
when unset (`PATH`, `SHELL`, `TERM`, `MAILCHECK`, `HISTFILE`, `HISTSIZE`,
`HISTFILESIZE`, `POSIXLY_CORRECT`) while the host leaves it unset. Bash
expands `~` after the `=` of a word shaped `name=…` and after each `:` in it
(`of=~/x`, `PREFIX=~/notes`, `PATH=~/bin:…`), and the guard renders it the same
way; `--opt=~/x` stays literal. An unknown program may expand a `~` bash
leaves to it, so each field of its operands, and of an environment value
(below), that starts with `~` (`~`, `~/…`, and `~user/…`, that user's home
from the password database) is judged both as written and with the home in
its place (`foo a["x"]=~/notes/MEMORY.md`, `foo '~/notes'`,
`foo '~alice/notes/MEMORY.md'`); `~+`, `~-` and `~N` stay literal, as no
program expands them. A short cluster's glued suffix and an option value that
start with `~` are read the same way (`foo -o~/notes/MEMORY.md`,
`ssh -M -S~/notes/x host`, `foo -C'~/notes' build`, the last also naming its
option dir with the home in place); under a `HOME` the command may set, such
a field is an unresolved write. Anything
else (a variable the command assigns, `$(…)`, `$((…))`, a positional
parameter) is unresolved, with its literal prefix kept. The guard tracks no
values in a word: `d=/tmp/x; rm -rf "$d"` is unresolved.

Each simple command, after its wrappers, is one of three kinds:

- read-only: it writes nothing but its redirects, and its words are never
  targets (`cat`, `grep`, `git log`);
- modeled writer: its targets are exactly the words its table names (`rm`,
  `cp`, `mv`, `tee`, `sed -i`, …);
- unknown program (`make`, `python3 -c …`, `curl -o`, anything with a `/` in
  its name): it writes its operands and its cwd, so it is denied when it runs
  inside a store (check 2), not when its cwd merely holds one. Each operand
  with no script
  byte (whitespace, quotes, `\`, `$`, a backtick, `;&|()<>{}`) is a target as
  a whole word, and so is each path field of it (`key=/abs`, `out:/abs`,
  `a,/abs`, `of=/`), a long option's value and a short cluster's glued
  suffix. An operand that holds a script byte (inline code, prose) is an
  unresolved write. So is any operand that does not render, and stdin from a
  pipe, heredoc or here-string. An operand that does not render is also
  judged by its literal start: its complete path fields are targets, and its
  literal prefix and the part of it after the last `=`, `:`, `,` or other
  path break are target prefixes under check 4 (`foo GIT_DIR=~/notes/$x`
  is denied; `foo GIT_DIR=../no$(true)tes` from a sibling of `~/notes` is
  allowed, as its prefix only reaches an ancestor). Its relative operands
  also resolve against each of its own option values that names an existing
  dir (at most 32 per call; past that the guard stops resolving operands
  against them, which is not a denial).

A target is a whole word in an output position. A regex, a replacement,
quoted prose or a data argument of a read-only command is never one, unless
the allowlist is withdrawn, which turns that command into an unknown program.
`build/` is the target `<cwd>/build/`, never `/`. A bare `/` is a target only
as a whole word (`rm -rf /`, `> /`, `cp x /`).

The guard denies a shell command when any of these holds, checked in this
order:

1. the shell reader fails (it panics), whatever the config; or the guard's own
   paths cannot be told (a broken config) and the command writes, is past the
   parse budget, or runs code the guard cannot read (opaque code, below). A
   command past the parse budget is denied only with a broken config;
2. the command writes and its cwd, or a dir it changes into, is inside a
   store, the state dir or the config (`git -C <store> commit`,
   `cd <store> && make`);
3. a resolved target is inside one of those, is a dir holding one
   (`rm -rf ~`), or is a hard link to a guarded file. A hard-link walk that runs out
   of budget denies too, on purpose;
4. an unresolved target's literal prefix ends in a dir inside one
   (`> ~/notes/$x`);
5. a write the guard cannot resolve has own words that name a path inside
   one, or a hard link to a guarded file. The own words are the call's
   operands, inline code, sed script, option values, and its heredoc or
   here-string body (`sed -n 'w ~/notes/facts/a.md'`,
   `python3 -c "…open('~/notes/x','w')…"` with the path written out);
6. a `find` with an action, another primary off its read list, or a
   primary built at run time runs from a start path the guard cannot
   resolve (`d=~/no; find $d\tes -delete`, `find "$d" -exec grep x {}
   +`): it may start in a store, so it is denied wherever it lands,
   read-only `-exec` commands included.

Everything else is allowed. That includes opaque code, a dir change the
guard cannot tell, a run-time name or a prefix that is only an ancestor of a
store (`~/no$(x)tes`, `"$x"` from `~`, `https://$c` read as `//`), inline
code naming `/`, `~` or `.`, a store name or token
elsewhere in the command, and a command past the parse budget with a sound
config. The residuals are listed below.

An unresolved write is an unresolved target
word of a writer, unknown program or output redirect; an unknown program's
script-byte operand or fed stdin; a modeled writer behind `xargs` (its
operands come from stdin); a relative write target, or an unknown program,
while a dir change is unresolved; `find`
or `fd` with an action (`-delete`, `-exec`, `-ok`, `-fprint`, `-fls`, `-x`,
`-X`); `sed -f`, or a sed script the guard cannot prove read-only; a shell run
on a script file (`bash x.sh`, `sh < f`); `source` and `.`; and a call made an
unknown program by withdrawal.

In check 5, a path field of the own words (a word, the path tokens inside it,
a short cluster's glued suffix) counts when it resolves inside a store, the
state dir or the config, against the cwd and every dir the command changes
into, with `..` and symlinks resolved both ways. A bare `/`, `.`, `..` or
`~`, a name elsewhere in the command, and a store's name or token in the text
never count: they only reach an ancestor of a store, or are not a write.

A `cd` or `pushd` operand that is a variable name may also change into that
variable's value, as under `cdable_vars`, whether or not anything visibly sets
it (`shopt`, a shell's `-O`, the host's `BASHOPTS`, however spelled): its
host value and every value the command binds to the name (an assignment, a
prefix, an `env` or `sudo` word, a `for` item, a declare-family operand,
`${NAME:=v}`) are dirs changed into too, so `bash -O cdable_vars -c 'cd HOME;
echo x > notes/MEMORY.md'` is denied. A value bound at run time (`read NAME`)
or appended to is a dir the guard cannot tell, and so is a name bash assigns
itself, as its run-time value is not the host's: `_`, every `BASH*`, `COMP_*`
and `READLINE_*` name, and bash's own variables (`PWD`, `OLDPWD`,
`PIPESTATUS`, `DIRSTACK`, `REPLY`, `OPTARG`, …), and a name bash assigns only
when unset, while the host leaves it unset. A dir the guard cannot tell does
not deny a command: `shopt -s cdable_vars; ls ~/notes; cd _ && rm facts/a.md`
is an accepted residual (below). `HOME` is the host's home.

Opaque code is shell code the guard cannot read, so it may compute any path.
The guard allows it, with no advisory note. It is:

- `eval` with a non-literal argument (a literal one is read as a script);
- `bash`, `sh`, `zsh`, `dash`, `ksh` or `ash` with `-c` and a non-literal
  script, reading its script from a pipe, or a heredoc or here-string that is
  not literal (a literal `-c` script, heredoc or here-string is read as a
  nested script);
- a command word that does not render and holds no literal `/`, or is a glob,
  since it may name a builtin or a function;
- `trap` or `alias` text that is not literal, and `env -S` with a non-literal
  value;
- an `env` or `sudo` assignment whose name is not an identifier
  (`BASH_FUNC_cat%%=…`);
- an arithmetic context (`(( ))`, `$(( ))`, `let`, a C-style `for`, the
  integer tests of `[[ ]]`, an array subscript, a substring offset or length)
  that holds a name whose value may be set at run time, or holds a command
  substitution (`read x; (( x ))`,
  `n=$(wc -l <f); echo $((n+1))`, `while read i; do echo $((i+1)); done`).
  A name set only from literal digits and operators stays readable
  (`for i in 1 2 3; do echo $((i*2)); done`, `n=0; ((n++))`). Any setter or
  positional source counts, and a nameref (`declare -n`, `typeset -n`,
  `local -n`; `export -n` un-exports and declares none) makes every name
  suspect;
- another way to run a value as code, while the command sets a name at run
  time: `declare -i`, `${!x}`, `${x@P}`, `[[ -v $x ]]` and `test -v` with a
  non-literal operand, a setter's name operand holding `[` (its subscript is
  arithmetic), an assignment to `PS4`; and always a name operand holding both
  `[` and `$` or a backtick (`read 'a[$(…)]'`);
- text the parser cannot parse. The statements before the error are still
  judged.

A call withdraws the read-only and modeled classes, so that every command in
it is an unknown program, when anywhere in it there is a function
definition, `eval` (literal or not), `alias`, `hash`, `enable`, `source` or
`.`; a name exported to a
command (`NAME=v` prefix, `env NAME=v`, `sudo NAME=v`, `export`,
`declare -x`, `set -a` or `set -o allexport`, and a shell's `-a` or
`-o allexport`, clusters included, read as `set` reads them) or assigned
while the host environment has it, unless
the name is `LANG`, `LANGUAGE`, `LC_*`, `TZ`, `NO_COLOR`, `CLICOLOR`,
`FORCE_COLOR`, `TERM`, `COLUMNS` or `LINES`; an assignment to `PATH`, `HOME`,
`IFS`, `CDPATH`, `PS4`, `ENV`, `BASH_ENV`, `BASH_CMDS`, `BASH_ALIASES`,
`GLOBIGNORE`, `EXECIGNORE`, `BASH_XTRACEFD`, `SHELLOPTS`, `BASHOPTS`,
`POSIXLY_CORRECT`, `BASH_COMPAT`, `BASH_LOADABLES_PATH` or `FUNCNEST`; a
computed setter name; or a target whose basename is or may match (as a glob)
an allowlisted command name, or an environment value with a dir part that
does (`ln -s /bin/rm ~/bin/gh`, `rm -f *`). A target the
guard cannot resolve withdraws only when the part of its last element before
the unresolved part could start an allowlisted program's name (`> "/tmp/out-$n"`
does not, `> "$d"` and `cp x "$d"` do). A `NAME=v` prefix, `env NAME=v` or `sudo NAME=v`
before an external program exports to that program alone, so it withdraws
only that call: `CREW_ID=x crew roster | jq .` leaves `jq` read-only. Before a
builtin, a function or a shell it withdraws the whole command.

An environment value, other than a safe-set name's, is judged like an
operand of an unknown program. A `NAME=v` prefix, `env NAME=v` or
`sudo NAME=v` is one for its own call (a prefix to `:` or `shift` too, which
outlasts them in POSIX mode). Once the command runs an unknown program or
withdraws the allowlist, every value it binds to a name is one for the whole
command, exported or not, as the guard does not track which names end up
exported: an assignment, an array element, a `for` item, `${NAME:=v}` and a
declare-family operand. A value read at run time (`read`, `getopts`,
`printf -v`, `select`) or appended (`NAME+=v`) is an unresolved write, judged
only by its own words (check 5); one that does not render is too, and is
judged by its literal start like an unknown program's operand that does not
render, under check 4 (`GIT_WORK_TREE=~/notes/$x git checkout -- .` is
denied; `GIT_WORK_TREE=../no$(true)tes git checkout -- .` from a sibling of
`~/notes` is allowed, as the prefix only reaches an ancestor of a store). A
value with a dir part (a `/`) whose basename is or may match an allowlisted
command name withdraws the allowlist, as it may name a file a program writes
and a later call runs (`X=~/bin/cat make; cat ~/notes/MEMORY.md`); a bare
name (`PAGER=cat`) does not. So `GIT_WORK_TREE=~/notes git checkout -- .`,
`DESTDIR=~/notes make install`,
`export GIT_WORK_TREE; for GIT_WORK_TREE in ~/notes; do git checkout -- .; done`
and `bash -a -c 'GIT_WORK_TREE=~/notes; git checkout -- .'` are denied, while
`PAGER=cat make build && grep x ~/notes/MEMORY.md` and
`GH_TOKEN=$(gh auth token) gh pr list` from `~` are not.

The wrappers `env`, `sudo`, `doas`, `nice`, `nohup`, `timeout`, `stdbuf`,
`time`, `command`, `builtin`, `exec` and `xargs` are skipped by a closed flag
table, and a flag that takes a value consumes it. `env -C` and `--chdir`, and
`sudo -D` and `--chdir`, change dir. Every word holding `=` between `env` or
`sudo` and the command is an environment assignment, whatever its name. An
unrecognised flag, a path-invoked wrapper (`./nice`) or a quoted `NAME=value`
in command position makes the call an unknown program over all its words,
with a dir the guard cannot tell. A command word, after the wrappers, that
holds `=` is an unknown program, a write the guard cannot resolve and a dir it
cannot tell; one holding a script byte (a path with a space) is an ordinary
unknown program. An `xargs` over a read-only command is
read-only; over a modeled writer, its literal operands are targets and its
stdin is an unresolved write; over anything else it is an unresolved write.
`xargs -I R` makes every word holding `R` unresolved.

In a tool's input, a JSON document inside a string under a path or unknown
key is read as input, with a budget of its own. Past that budget the call is
denied as past what the guard reads, and the string is no longer judged by a
prefix of its tokens. A content or edit text is a file's own text, not input.

Read-only commands, by name and argument shape. A command is read-only only
when its flags pass its entry: `rg`, `fd`, `find`, `sort`, `uniq` and `awk`
take only listed flags; `git`, `gh`/`glab`, `date` and `diff` take any flag
except the listed ones. A flag that fails makes it an unknown program, and a
long option abbreviation that could also be a disallowed one is disallowed.

- No flag of these writes a file or runs a program, so every flag is
  allowed: `cat head tail wc ls stat readlink realpath basename dirname cmp
  du df md5sum sha1sum sha224sum sha256sum sha384sum sha512sum b2sum cksum
  echo printf test [ true false : pwd which whereis type nl od hexdump
  strings cut tr comm join paste fold rev tac id whoami uname column grep
  egrep fgrep jq`, `priors` and `crew`. `cd`, `pushd` and `popd` are
  read-only dir changes.
- `date` without `-s`/`--set`; `diff` without `-l`/`--paginate`; `sort`
  with its listed flags, where `-o`/`--output` makes it a modeled writer and
  `-T`, `--temporary-directory`, `--compress-program` or an unlisted flag
  makes it an unknown program; `uniq` with its listed flags and one operand
  (a second operand is a target).
- `sed` without `-i`, `--in-place` (any abbreviation or cluster) and `-f`,
  with a script the guard proves read-only: no `w`, `W`, `e`, `r`, `R`, `a`,
  `i`, `c` or `y` command, no `s` flag `w` or `e`, and nothing it does not
  parse. Those letters in a regex, replacement or label do not count.
- `awk`, `gawk`, `mawk` and `nawk` with only `-F`, `--field-separator`, `-v`,
  `--assign` and `--`, and a program holding none of `>`, `|`, `@`, `system`,
  `getline`, `close`, `fflush`.
- `rg`, `fd` and `find`, each with a closed list of flags (rg without
  `--pre`, `--pre-glob`, `--hostname-bin`, `-z`, `--search-zip`; fd without
  `-x`, `--exec`, `-X`, `--exec-batch`, `-l`; find with no action and no
  `-files0-from`). Anything unlisted is an unknown program.
- `git` readers on the closed list of global options and reader
  subcommands, with `-c`, `--exec-path`, `--ext-diff`, `--textconv`, `-O` and
  `--output` handled as running a program or writing; and
  `worktree list`, `worktree repair` and `worktree prune`. `git -C`,
  `--work-tree` and `--git-dir` change dir.
- `gh` and `glab` on a closed list of groups and verbs that write no local
  file: for `gh`, `pr`, `issue`, `repo view|list|create|edit|…` (`create`
  without `--clone`, `-c`, `--source`, `--remote`, `--push`), `api`, `run`,
  `release`, `search`, `workflow`, `label`, `status`, `cache`, `secret`,
  `variable`, `ruleset`, `gist`, `auth status`; for `glab`, `mr`, `issue`,
  `api`, `repo view|list`, `ci`, `release list|view`. Any `-O`, `--output`,
  `-D` or `--dir`, and anything unlisted (an extension, `repo clone`, `pr
  checkout`, `release download`, `alias`, `config`, `codespace`, `browse`),
  is an unknown program.
- the builtins that write no file: `set shift exit return break continue
  export local declare typeset readonly unset read mapfile readarray getopts
  let shopt wait umask sleep`. `mapfile -C` runs a callback and is opaque
  code.

Modeled writers, whose every operand is a target (sources included, so
`cp ~/notes/x /tmp` is denied), and whose option values are too for `touch`,
`truncate`, `cp`, `mv`, `ln`, `install`, `chmod`, `chown` and `chgrp` only: `rm rmdir mkdir touch tee
truncate cp mv ln install chmod chown chgrp`, `dd` (the `of=` and `if=`
values), `sort -o`, the second operand of `uniq`, and `sed -i`, whose file
operands are the targets while its script is judged as for read-only `sed`.
Each has a table of value-taking letters to split short clusters (`-tDIR`,
`-m755`); a letter not in it makes the call an unknown program. A glued
`sed -i` suffix holding `/` or `*` is an unresolved write. Output redirects
(`>`, `>>`, `>|`, `&>`, `<>`, `{n}>`) to a file are targets on any command.
`cp --target-directory=~/x` keeps the `~` literal, as bash does.

`LSP` and an MCP tool are reads when the tool's last name segment starts with
`search` or `list_`, or is `get_file_contents`, `read_file` or
`read_text_file` or ends with one of them, and the segment holds no write verb
anywhere in it (replace, write, edit, create, delete, move, save, add, set,
start and the like). A read-shaped name that holds one, such as
`list_commits` or `list_assets`, is judged as an unknown tool.

What the guard does when it cannot load its inputs depends on what is
missing. A host with no trust file (`/etc/priors/trust.toml`) is inert, and
the guard allows every call. A missing user config loads the defaults, since
an agent can delete the config and a missing file must not open the guard. A
trust file that fails the ownership walk, or a trust file or user config
that cannot be read, parsed or validated (unknown keys, trust-file keys in
the user config, a bad state dir), denies every call that may write, naming
the load error. With such a broken config a shell command that writes, is
past the parser's budget or runs code the guard cannot read is denied, since
the guard cannot tell its own paths, and so is every `git commit`. These
also deny, with a sound config: a call whose tool input cannot be read, a
shell command that is neither a string nor a list of strings, a shell reader
that panics, a guard that panics and a guard that runs past 750 ms. They are guard malfunctions, not
shell the guard could not read.
It fails open only where hookyard abstains (a call it does not route, a
handler that crashes or runs past its budget) and on an envelope priors cannot
read within 800 ms, which fails open like a handler past its budget. Load on
the host can cause either.

The guard emits no advisory note for a command it allows without reading. A
note on every awk program, jq filter or polling loop is noise, and a note the
model sees every few commands teaches it to ignore the real refusals.

### Accepted residuals

The guard is not a sandbox. It allows everything it cannot read, and it does
not see:

- opaque code (above): a non-literal `eval` or `sh -c`, arithmetic over
  run-time values, a script piped to a shell; text the parser cannot parse,
  past the statements before the error; and a command past the parse budget;
- a store path the command computes (`${HOME%%h*}`, `dirname`, `base64 -d`, a
  file's content, a script file) through an unresolved write whose own words
  do not name it;
- a write whose target has a run-time name, or a literal prefix that is only
  an ancestor of a store (`> ~/no$(x)tes`, `"$x"` from `~`, `https://$c` read
  as `//`);
- a dir change the guard cannot tell (an opaque `cd` operand, `cd -`, `popd`,
  an unrecognised wrapper flag, a command word holding `=`), and more than 32
  option values naming dirs in one call;
- a dir change past the guard's dir cap: it follows at most 32 candidate
  dirs, and relative `cd`s multiply them (about six nested ones fill it), so
  a later relative `cd` is not followed even into a store, as in
  `cd x1; …; cd x6; cd ~; cd notes; rm MEMORY.md`; an absolute `cd` past the
  cap still is;
- a `cd NAME` through a name bash sets (`_`, `BASH_REMATCH`, `OLDPWD`,
  `BASH_ARGV0`), or into a value `NAME` got outside the command's text (a
  shell profile, an earlier call, a script file a shell runs); a value set
  through `eval` or `source` is not tracked either;
- a run-time name bound without a value (`{d}>` redirects, `(( d = $$ ))`,
  `let d=5`);
- option words handed to a name-setting builtin that do not render
  (`compgen $(echo -V) d`, `wait $(echo -p) d`), a short cluster's suffix or
  an option value built at run time, and an opaque option value that is a dir
  (`--wd=$X`: it is not read as one);
- a value that does not render at all, which never withdraws the allowlist
  (`PAGER=$(echo ~/bin/cat) make`);
- a `~user` cut by an unrendered part, and a `~` or `~user` a modeled writer
  or reader leaves literal: the home-in-place reading covers unknown
  programs' operands and environment values only;
- `set -k`, `set -o keyword` and `bash -k`, which turn operands into
  assignments;
- a write through `/proc/self/fd/N`, or through `/proc/<pid>/fd`, `cwd` or
  `root`, and a bind mount;
- a home a program spells with its own token rather than `~` (ssh's `%d` in
  `-S` or `ControlPath`), which is judged as written;
- inline code that names the root, the home dir or the cwd, an ancestor of a
  store: an awk `system()` or a python
  `shutil.rmtree` of `/` is allowed;
- an unknown program's own behaviour (Makefiles, scripts, config it reads), a
  path an interpreter assembles from pieces, and an archive or patch unpacked
  from a cwd that holds a store;
- state an earlier call of a persistent shell left (`PATH`, functions,
  aliases, variables, `CDPATH`, the dir stack, a replaced or shadowed
  allowlisted program, a replaced `gh` or `crew`);
- code that an allowlisted reader runs from config or hook files, written by
  this or an earlier call to a path outside the stores: git hooks and git's
  global `core.hooksPath`, `core.fsmonitor` and `core.pager`, gh's browser, an
  rg config file;
- `gh … --web`, which launches a browser while run as a reader;
- `git add`, `git fetch` and `git push` run in or on a store, and any other
  git reader's writes to git's own index, objects and refs (these count as
  git reading; `git reflog`, `reflog show <ref>`, `reflog list` and `reflog exists` read, while
  every other `reflog` subcommand (`expire`, `delete`, `drop`, `write`) writes); `git commit` is a write, so it
  is refused in a store;
- an environment value a program runs as code (`PAGER='sh -c …'`), which is
  judged only for the paths it names;
- an unknown-key string longer than 4096 bytes, which is not judged at all,
  so a packed list padded past it passes;
- a variable a shell profile sets, macOS Unicode normalization, and a data
  name in another case on a case-insensitive file system;
- an MCP tool named like a read, with no write verb, that writes, and an MCP
  tool that runs a command under a key other than `command` (a
  process-interaction tool's `input`);
- a fact edited through a hard link created after the check, a call
  hookyard does not route, a call after hookyard abstains for a handler that
  crashes or runs past its budget, and a race that swaps a path between the
  check and the write.

What the guard refuses stays on the near side of these: a write it can
resolve, an unresolved write whose own words name a store path, and a
`find` write from a start path it cannot resolve. The
stronger option, a dedicated store user that makes the checkouts unwritable
to the agent uid, is tracked in
[#284](https://github.com/noamsto/hookyard/issues/284).

It over-denies:

- a shell write to a store fact, and any write while running in a store,
  `git commit` included;
- a write that may name a dir holding a store (`cmake ..` from a dir directly
  under one, `foo .` or `cp x .` from `~`), and an ancestor target
  (`cp x ~/`, `rm -rf ~`);
- an unknown program's operand or cluster suffix that names a store or a dir
  holding one (`foo .` from `~`), including a packed operand after `=`, `:`
  or `,` even when it is a remote path (`host:/…`);
- a read-only command given a flag outside its list, which is judged as an
  unknown program, so its operands are targets: `awk '$1 > 5' f` is allowed,
  `awk '$1 > 5' ~/notes/facts/a.md` is not, and neither is `sort -T`
  naming a store or `gh pr checkout` run in one;
- a read of a store file through an inline-code program (an awk program with
  `>` in it, `python3 -c`) given a store fact as an operand;
- a command that withdraws the allowlist and names a store path as a resolved
  target: any exported or host-environment name outside the safe set
  (`GIT_PAGER=cat git log ~/notes/MEMORY.md`), and any `PATH`, `IFS` or
  `BASH_ENV` assignment;
- an environment assignment value that names a store or a dir holding one,
  even when the program ignores it (`PATH=~:$PATH x` from anywhere);
- any value the command binds that names a store or a dir holding one, once
  it runs an unknown program or withdraws the allowlist, exported or not
  (`d=~; make`);
- a quoted `~` or `~user` in an unknown program's operand, a cluster suffix
  or an option value, read with the home in place too (`foo '~/notes/x'`,
  `foo '~alice/notes/x'`, `foo -o'~/notes/x'`);
- an environment value naming a path whose basename is an allowlisted
  command, which withdraws the allowlist even when nothing writes it
  (`X=~/bin/cat make; cat ~/notes/MEMORY.md`);
- a `cd NAME` where `NAME` is a host variable, or one the command binds,
  which also changes into its value with `cdable_vars` off (`cd NOTES; rm
  facts/a.md` from anywhere, when `$NOTES` is a store);
- an unknown tool whose input holds, under a path key, `.`, `..`, `/`, or a
  word that names a store or a dir holding one relative to the cwd
  (`{"path":"notes"}` from `~`), though the delegation tools (`subagent`,
  `task`, `agent`) are reads, so their prompt text is not judged;
- a write tool's text under an unknown key (or a content key when the input
  has no path key) that holds a path token naming a file in a store (an issue
  comment body naming `~/notes/MEMORY.md`), though a dir that only holds a
  store, such as a bare `/` or `~` in an event description, is prose and is
  not judged; and a path-key string any token of which names a store or a dir
  holding one (`a,notes` from `~`);
- an MCP read tool outside the list that names a store's `.git`
  (`read_multiple_files`);
- an embedded JSON document in a tool input that is past its budget.

## Store repositories

Each store is its own private git repo. Run `priors lint` there as a
required check: [`store-ci.example.yml`](store-ci.example.yml) is a
starting point. It runs on pull requests, on push to `main` and on push to
`review/**`: a PR opened by the Action's `GITHUB_TOKEN` starts no
`pull_request` run, so the push run reports `lint` on the PR's head commit.

Rolling out the review-PR flow on an existing store:

1. Bump `PRIORS_REF` in the store's CI to a hookyard rev that includes this
   change (the store lint skips the content and size gates for reviewed facts,
   and `index-sync` tolerates a merged reviewed fact), and add the `review/**` push trigger.
2. Install [`store-review-pr.example.yml`](store-review-pr.example.yml) and
   enable "Allow GitHub Actions to create and approve pull requests".
3. Set `push = true` in the user config.
4. Re-run the gates on facts flagged before this change: move
   `$XDG_STATE_HOME/priors/local/personal` aside, then run `priors import`
   inside an engine session. Facts that now pass publish; the rest are flagged
   again and proposed for review. Delete the moved-aside copy once you have
   checked nothing is missing (`gtrash put`).

Under `[boundary]` a checkout is not in the owner's home. Each lives at
`<root>/<store id>`, owned by the store account, under a root-owned root
(`/var/lib/priors-store` on NixOS, `/var/db/priors-store` on darwin), with the
owner's user in the account's group for read and traverse only. The trust
file's `path` names it. Move an existing store by a fresh clone as the store
account, never a `chown`: the old checkout's `.git/config` or hooks could have
been written by an agent and would then run as the account. Push what is
unpushed from the old checkout, then delete it.

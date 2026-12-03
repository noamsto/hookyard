# Store boundary: priors checkouts the agent's uid cannot write

**Status:** design settled for [#284](https://github.com/noamsto/hookyard/issues/284).
The priors side (§5–§8) is implemented. The nix-config side (§10) is specified here
for a separate change. Owner decisions are marked **Owner decision**, each with
its options and a recommendation (§12 lists them).

## 1. Problem

Agent sessions run as the owner's uid. Until now, the one thing between them and
a store checkout (`[stores.*].path` in `/etc/priors/trust.toml`) has been the
`pre_tool` write guard. It judges each tool call, and each Bash command it reads
statically ([README, *Write guard*](../priors/README.md#write-guard)). A static
reader of bash cannot be complete:

- Five hardening rounds (#263, #264/#266/#267, #270/#273, #276) each hit their
  review cap.
- The default-deny redesign (#277, PR #282) still shipped with open families
  (#283, #284's comments: `/proc/self/fd` writes, the ssh `%d` token, run-time
  names bound without a value, unrendered option words, `~user` cut by an
  unrendered part).
- Each round refuses more ordinary commands. In one dispatcher session on
  2026-11-09/10 it refused all of these, and none of them wrote near a store:
  - `W=<literal path>; git -C $W status`;
  - a polling loop using `$((i*15))`;
  - an inline `awk`/`tr` pipeline;
  - a `jq` filter containing `//`;
  - a command holding an `https://` URL;
  - a `drv=<value>` assignment.

The kernel already has a complete answer: a uid cannot write a file it lacks
permission for, whatever program it runs. This doc moves the boundary there.
The guard then becomes what #284 calls it, an advisory tripwire that explains a
refusal before the kernel's `EACCES`.

## 2. The boundary

- A system account, `priors` (group `priors`), owns every store checkout.
- The owner's login user, which is the uid agents run as, is a member of group
  `priors`. That gives it read and traverse access only, never write.
- Only the store account writes a checkout. It does so through one narrow entry
  point, the **store service** (§5).
- The trust file declares the boundary (`[boundary]`, §4). The guard checks the
  filesystem matches before it relaxes (§7).

What the agent's uid can no longer do, with no guard involved: write, create,
rename or delete anything in a checkout (`echo x > facts/x.md`, `cp`, `sed -i`,
`git -C <store> commit`, `rm`). Each of these fails with `EACCES`.

What it still does as itself:

- every read: `list`, `show`, `search`, the tier-1 index and the session-start
  block;
- the routing and provenance gates of `priors add`;
- its own host-local layers and quarantine.

## 3. Store account and layout

| path | owner | mode | why |
|---|---|---|---|
| `/var/lib/priors-store` (NixOS), `/var/db/priors-store` (darwin) | `root:root` | 0755 | every ancestor of a checkout must be unwritable by the agent's uid, or an agent renames the checkout away and puts its own dir in its place |
| `<root>/<store id>` (the checkout) | `priors:priors` | dirs 0750, files 0640 | group read for the owner, nothing for others; git keeps it with `core.sharedRepository = 0640` and the service's `UMask=0027` |
| `/var/lib/priors-home` (NixOS), `/var/db/priors-home` (darwin) | `priors:priors` | 0700 | the account's home: its ssh deploy key and nothing else |
| `<socket root>/<store id>.sock` | `root:priors` | 0660 | the store service's socket (§5) |

**Checkouts leave `$HOME`.** Today the checkout is at `~/memory/personal`.
`~` and `~/memory` are the owner's, so any write they allow (a rename of
`personal`, a new symlink in its place) swaps the store under priors. The trust
file's `path` names the new location. No code hard-codes it.

**Migration is a fresh clone, never a `chown`.** An agent could have written the
old checkout's `.git/config` (`core.fsmonitor`, `core.sshCommand`, an `alias`)
or `.git/hooks`. Under a `chown`, those would run as `priors`. nix-config's
activation clones the pinned remote as `priors` into the new path. It sets
`user.name`, `user.email` and `core.sharedRepository = 0640` in the new
checkout's own `.git/config`, and leaves HEAD tracking `origin/<branch>` with a
fetched remote-tracking ref, since the push gate requires one. The old checkout
stays where it is for the owner to push any unpushed commits, then delete. No
priors command reads it, since the trust file names the new path.

**Git reads across uids.** Git refuses to read a repository another uid owns
("detected dubious ownership") unless `safe.directory` names it. That covers
priors' own reads too: `pin.Check` runs under the user's git config on purpose,
so the same check covers what the owner's own `git` would see. nix-config sets
`safe.directory` for each store path in the owner's global git config. That
covers priors' reads and the owner's interactive `git log`.

## 4. The switch: `[boundary]` in the trust file

```toml
[boundary]
store_uid = 961   # the store account's uid; the table's presence turns the boundary on
push      = true  # the store service pushes after each commit (default false)
```

- **Root-owned.** The trust file is root-owned, so an agent cannot flip the
  switch. A key in `config.toml` would be one an agent can rewrite.
- **Validation.**
  - `store_uid` is required, an integer from 1 to 4294967294. Root is refused.
  - `push` is a bool.
  - Unknown keys fail the load like any other trust key, so an older priors
    fails closed on a trust file that has the table.
- **`config.toml` cannot set it.** Naming `boundary` there is an error that
  names the trust file.
- **`push` lives here.** The service runs as `priors` and never reads the
  owner's `config.toml`, so its push setting comes from the trust file. Commit
  is always on for the service.

## 5. The store service (the narrow entry point)

**Owner decision: socket service or sudo.**

- (A) A socket-activated service (recommended):
  - one unix socket per store, `<socket root>/<store id>.sock`;
  - the socket root is compiled in: `/run/priors-store` on Linux,
    `/var/db/priors-run` on darwin. darwin's sealed system volume has no
    `/run`, and `/var/run` is cleared at boot while launchd loads the daemon
    before nix-darwin's `postActivation` could recreate a dir there, so the
    root sits on persistent `/var/db` (§10);
  - systemd `Accept=yes` (launchd: `inetdCompatibility`, `Wait = false`) starts
    one `priors store serve <personal|work>` per connection, as user `priors`,
    with the connection on stdin and stdout.
- (B) A `sudo` rule restricted to the same command line.

(B) is simpler, but memory-layer §4.4's preconditions rule it out. They forbid
any `NOPASSWD` rule, and any sudo rule at all on a `separate` host. The same
server would run behind sudo unchanged, since it reads its request from stdin.

**The command line is fixed.** The unit holds the whole argv:
`priors store serve personal` or `priors store serve work`. The server refuses
everything else before it reads a byte, with exit 2: a missing or extra
argument, any word starting with `-`, a path, `..`, a case variant, an empty
or multi-line name, or an unknown verb.

**Preconditions, before any request is read:**

- the trust file loads and has `[boundary]`;
- the real and effective uid both equal `store_uid`;
- the named store is configured (`work` on a personal profile is refused);
- stdin is a unix stream socket whose peer credentials can be read
  (`SO_PEERCRED` on Linux, `LOCAL_PEERCRED` on darwin). The peer's uid goes into
  the commit as a `Priors-Caller-Uid:` trailer.

Refusals before the socket check go to stderr, where the journal keeps them.
The client then reports that the service closed without a reply.

**The request** is the only input the caller controls:

- one JSON object of at most 64 KiB, read until EOF (the client half-closes);
- decoded strictly: unknown fields, trailing data, a second object, a missing
  or unknown `v` or `op`, and invalid UTF-8 are all refused;
- it never names a store, a path, a flag or an option. The store comes from
  argv; the fact's path comes from its own frontmatter, as `priors add`
  computes it.

```json
{"v":1,"op":"publish","fact":"<the whole fact file>"}
{"v":1,"op":"index"}
```

**The response** is one JSON object:

```json
{"outcome":"published","path":"<abs>","warning":"…","reports":["…"]}
{"outcome":"indexed","path":"<abs, only when MEMORY.md changed>"}
{"refused":"<policy>"}
{"failed":"<machinery>"}
```

**`publish`** runs every gate that does not depend on the caller's session,
using the trust file only (built-in redaction rules, the pinned scanner):

1. Parse the fact. Refuse unless it is `confidence: proposed`,
   `node_type: memory` and has no `flags`. It never rewrites them.
2. `lint.FactRules`, the secret scanner, then the content and size gates. Any
   flag refuses ("would be flagged").
3. The checkout's pin check, the duplicate check, then `lint.Candidate`.
4. `CheckWrite`, the atomic write (0640), and `MEMORY.md` regenerated.
5. The commit gate (`commit.Checkout`), then the push gate when
   `[boundary] push` is set.

**`index`** regenerates the checkout's `MEMORY.md`, and commits it when it
changed.

**Locking.** The service serialises its writers with an `flock` on
`<checkout>/.git/priors-store.lock`, a 0600 file only `priors` can open. An
agent cannot hold it to stall the service. The client still takes its own
state-dir lock around routing and its duplicate check.

**Time bounds.** The service bounds each connection itself at 45 s, covering
the request read, the lock wait and the op. The unit's `RuntimeMaxSec` (90 s,
§10) is the backstop that kills a server stuck past its own bound, and the
socket's `MaxConnections` caps how many run at once.

**The client** dials the socket with a 60 s deadline, writes the request,
half-closes, then reads a response of at most 1 MiB. A missing socket is a
refusal that names its path. A client that gives up at 60 s with no reply
reports "outcome unknown": the service may still have committed the fact.

## 6. What runs where

| step | runs as | why |
|---|---|---|
| identity, session, routing (`route.WriteDest` over the caller's cwd) | agent uid | needs the caller's cwd, repo and env |
| gate 2, provenance (hookyard's record and the shell markers) | agent uid | reads the caller's state dir |
| local layer, quarantine (`flagged`, `quarantined`) | agent uid | host-local, per user, never synced |
| user config extras (`work_names`, `rules` additions) | agent uid | additive only; the trust-file floor binds in the service too |
| a `published` fact: the gates again, write, index, commit, push | `priors`, through the service | the checkout is the account's |
| reads | agent uid, through group read | unchanged |

**Residual: gate 2 is client-side.** A caller that talks to the socket directly
skips the provenance flags. This is today's documented residual: gate 2 "catches
an agent's mistakes, not a forger". What still binds a direct caller is the
content gates, the refusal of anything but a clean `proposed` fact, and the
commit gate.

## 7. The guard's new role

**Detection: is the boundary in place?** The trust switch alone does not relax
the guard. The guard checks the filesystem, lazily, only when a shell verdict
would otherwise deny for uncertainty, so a command it can read pays nothing.
For every configured store, each of the following must hold for the boundary to
count as in place:

- every ancestor directory of the store path, as written and with symlinks
  resolved, is not writable by the calling process (`access(W_OK)` fails) and
  is not owned by its euid;
- the resolved checkout root is a directory owned by `store_uid`, not writable
  by the calling process, and not owned by its euid;
- its `.git` is a directory, not a gitfile or a symlink. Either of those would
  point git at a dir outside the checkout, which the walk never sees;
- a walk of the checkout finds every directory, regular file and symlink not
  writable and not owned by the calling euid. The walk never descends into a
  symlinked dir.
  - Files under `.git/objects` are checked too, against their own budget of
    `1 << 17` files, so the main budget of 20000 entries does not erode as the
    store grows. Over that budget the boundary counts as not in place; `git gc`
    packs loose objects and brings the count back down.
  - A symlink is checked as git sees it: `access(W_OK)` follows it, so a link to
    a writable target fails, while the owner rule asks about the link itself.
  - Over either budget, or a walk error, counts as not in place.

The owner rule matters: an owner can `chmod` its way back to write access. A
process running as root, or as the store account, finds the store writable, so
the guard stays strict there.

**Verdicts with the boundary in place** (shell calls; "allow" means no reason
and no message):

| branch | switch off (today) | boundary in place |
|---|---|---|
| a command past what the reader reads (its budget, or a fallback) | deny | allow |
| shell code the reader cannot read (`eval`, arithmetic over a run-time value, a script built at run time, …) | deny | no deny for that; the proven checks below still run on whatever the reader resolved |
| a broken config | deny writes | deny writes (a broken config cannot show the switch) |
| a write while the command runs in a guarded root | deny | deny |
| a resolved target inside, or an ancestor of, a guarded root | deny | deny |
| a resolved target that is a hard link to a guarded file | deny | deny |
| a resolved target with links the store walk could not match (its budget ran out) | deny | allow: the config file and indexes are matched directly, so an unmatched link is either a store file, which the kernel guards, or a file the guard does not protect (the state and config residual below) |
| an opaque target whose literal prefix lies inside a guarded root (`~/notes/$x`) | deny | deny |
| an opaque target whose literal prefix only holds a guarded root (`/`, `~/`; a URL the reader splits at its colon leaves `//…`) | deny | allow: the write could land anywhere below the prefix |
| an unresolved write from a dir the guard cannot tell | deny | allow |
| an unresolved write with a guarded root in reach | deny | allow |

Non-shell tools are unchanged. That includes the heuristic that judges an
unknown tool's free-text strings as paths, behind the `SubagentHandback would
write /` refusals. It is a follow-up (§11).

**Switch off: byte-identical.** With the switch off, every verdict is today's,
and the existing guard tests pass unmodified.

**Switch on, detection failing: one added clause.** Every verdict is today's,
except that the uncertainty denials (the rows whose last column says allow)
gain the clause
`(the filesystem boundary is not in place: <first failing check>)`. A
misconfigured host thus says why it is still strict.

**Residual: the state dir and the config.** priors' state dir and
`config.toml` belong to the owner's uid, so the kernel does not cover them.
With the boundary in place, an unreadable command that writes them is allowed.
A write the guard can prove still is not.

- *Why this is acceptable.* The design already treats these paths as
  owner-writable: §4.2's config table puts security-relevant keys in the trust
  file, and gate 2 catches mistakes, not forgers.
- *The alternative fails.* Keeping the guard strict for them would keep
  refusing `W=/x; git -C $W status`, since a dir the guard cannot tell could
  hold them.
- *Follow-up.* Moving the local layers under the store account is §11's.

**Owner decision: root-equivalent hosts.** File modes cannot show whether the
agent's uid has a route to root: a rootful `docker` group, a Nix trusted user,
a `NOPASSWD` rule. With one, an agent can write the store as root, or as
`priors`, past the kernel boundary. With the boundary in place, the guard no
longer refuses the unreadable commands that might do that. The owner's hosts
fail §4.4's preconditions today (`docker`, `trusted-users`).

The concrete exploit, on a host with a rootful `docker` group (the owner's
today): `docker run -v <storeRoot>:/s alpine sh -c "$(…)"`. Today the guard
denies it as shell code it cannot read. With the boundary in place it is
allowed, and the container writes the store as root. Against that vector the
boundary is weaker than today's guard. The options:

- (A) nix-config writes `[boundary]` on every host that deploys the store
  account.
  - The kernel then closes every non-root write: all mistakes, and any forgery
    that does not first escalate.
  - It removes the false refusals of §1 on the owner's hosts.
  - It trades away today's refusal of the exploit above: root escalation
    becomes a stated residual, as attestation already is on an `owner-admin`
    host. Today's guard is no wall against a deliberate forger either (the open
    #283 and #284 families), but it does refuse that command.
- (B) nix-config writes `[boundary]` only where §4.4's non-root-equivalence
  assertions pass, the same pattern as its empty attestation allowlist. The
  owner's hosts keep the strict guard until they drop `docker` and
  `trusted-users`.
- (C) (A), plus a small `os.Getgroups()` check in the guard's `uncertain()`:
  the guard stays strict while the calling process holds a privileged group
  (the attest host check's list: `wheel`, `admin`, `docker`, …).
  - It keeps today's protection on root-equivalent hosts, at the cost of the
    owner's relief there until `docker` and `trusted-users` are dropped. On the
    owner's hosts today this is (B).
  - A Nix trusted user is not a group, so the check sees it only when it is
    granted through one (`trusted-users = [ "@wheel" ]`).

Recommended: (A) if the owner accepts that trade for removing the false
refusals; otherwise (C). The priors code is the same under (A) and (B), whose
gating lives in nix-config; (C) is a follow-up guard check.

## 8. Commands under the switch

| command | under `[boundary]` |
|---|---|
| `add` | gates and routing as today. A `published` outcome goes to the service's `publish`; `flagged` and `quarantined` stay local |
| `index --write` | the checkout's index goes through the service's `index`; local and quarantine indexes stay local |
| `list`, `show`, `search`, `index`, `lint`, the session-start block | unchanged (group read, `safe.directory`) |
| `import`, `lint --move-flagged`, `attest` (every mode, `--check` included, whose fetch writes the object store) | refuse before any lock or write: `<cmd> does not run through the store service yet (#284 follow-up); the checkout is owned by the store account` |
| `verify` | unchanged: it runs as `priors-verify` over its own mirror |

## 9. The open questions of #284

**How the owner edits facts by hand.** **Owner decision.**

- (a) A `priors edit <name>` service op, gated like `add`. It copies the fact to
  a temp file, runs `$EDITOR` as the owner, and publishes the result through
  the service.
- (b) A password-typed `sudo -u priors -s` (or `$EDITOR`) for raw repair.
- (c) A separate human login in a writers group, never the uid agents run as.

Recommended: (a) for routine edits, as a follow-up, and (b) for repair. (c)
needs a second login the owner would have to keep separate from every agent
session.

The Obsidian vault (memory-layer §4.8) becomes a read-only viewer. Obsidian
cannot write its `.obsidian/` state into a checkout it cannot write. The
options:

- point the vault at a read-only bind mount, with its own state elsewhere;
- give it a vault dir that symlinks the checkout's fact dirs;
- give up the vault.

This is a stated residual. Nothing in priors depends on it.

**How git operations inside the checkout run.** As `priors`, inside the service:

- the commit, through the same commit gate;
- the push, from the build-pinned git dir in the environment built from nothing
  (`pin.PushEnv`);
- a future `sync` (below).

*Push authentication.* That environment has no `HOME` and no agent socket, and
the pinned ssh config names no identity. So ssh uses the store account's
default identities, found through `getpwuid`:

- **Where the key lives.** A per-store deploy key with write access sits at
  `~priors/.ssh/id_ed25519`, under `/var/lib/priors-home`.
- **Who provisions it.** Root, outside the Nix store (agenix, sops, or
  `install -o priors -m 0600`). This is an owner provisioning step.
- **Readable under the sandbox.** The service needs to read the key under
  `ProtectSystem=strict`. It writes nothing there: the known_hosts file is
  pinned and `UpdateHostKeys` is `no`.
- **The commit identity** is the checkout's own `user.name` and `user.email`,
  set at clone.

**Owner decision: the deploy key.** (A) a per-store read-write deploy key
readable only by `priors` (recommended). (B) Push as the owner instead.

- (B) fails, because the push's tracking-ref update writes the checkout.
- Lending the service the owner's ssh-agent would hand the store account the
  owner's every key.

*Sync.* Today a sync is outside priors (§4.8), which the boundary rules out:
only `priors` can update the checkout. A service `sync` op, run by a timer and
on demand:

1. fetches the pinned remote with the deploy key;
2. re-runs the lint and the commit gate's classifier on the fetched tree;
3. fast-forwards only, and refuses to move onto content that fails.

It is a follow-up (§11), and a prerequisite before `[boundary]` is turned on
for a store written from more than one host. Without it the push gate refuses
once another host has pushed.

**The interaction with `confidence: reviewed` (#239).**

- `priors attest` needs the human's hardware key and a terminal, so it cannot
  run as `priors`. Its sign half stays the owner's.
- A service `attest` op (a follow-up) takes the signed entry. It re-runs
  `commit.Gate` with the entry's binding, writes the fact and `.attest/<name>`,
  commits, and pushes to the default branch, as `attest` does today.
- The `separate` host rules hold as they are. The store service adds no sudo
  rule and no privileged group.
- Until the op lands, `attest` refuses under `[boundary]`, so turning the
  boundary on costs attestation on that host (§11, rollout).

**darwin.** The same design, through nix-darwin:

- the account and group are declared in `users.users` and `users.groups` and
  listed in `users.knownUsers` and `users.knownGroups`, with a fixed uid and gid;
- the checkouts live under `/var/db/priors-store`;
- the store service is a `launchd.daemons` entry with `UserName`, `Sockets` and
  `inetdCompatibility`;
- the socket root is `/var/run/priors-store`.

macOS has no `fs.protected_hardlinks`, so an agent can hard-link a store file
it cannot write. The link still cannot write the file, which stays 0640 and
`priors`-owned. Replacing it needs the checkout dir, which the agent cannot
write.

**memory-layer §4.3a: "a store that can only be written through its own tool
fails R8".** Amended. R8's concern is a store that only its tool can read or
carry. Under the boundary the store is still plain markdown in git, readable
by any tool and portable. Only writes on this host go through `priors`, and
they go through the same gates as before.

## 10. nix-config side (specified, not implemented here)

For `nixos/core/priors.nix`, which darwin shares through `darwin/default.nix`,
and `home/ai/priors/default.nix`. `cfg` is `config.priors`, and `${priors}` is
`lib.getExe cfg.package`.

**Options.**

```nix
options.priors.boundary = {
  enable  = lib.mkEnableOption "the store account owning every checkout (hookyard#284)";
  uid     = lib.mkOption { type = lib.types.int; default = 961; };
  gid     = lib.mkOption { type = lib.types.int; default = 961; };
  push    = lib.mkOption { type = lib.types.bool; default = true; };
  storeRoot = lib.mkOption {
    type = lib.types.str;
    default = if pkgs.stdenv.isDarwin then "/var/db/priors-store" else "/var/lib/priors-store";
  };
  home = lib.mkOption {
    type = lib.types.str;
    default = if pkgs.stdenv.isDarwin then "/var/db/priors-home" else "/var/lib/priors-home";
  };
};
# personalStore.path defaults to "${storeRoot}/${personalStore.id}" when boundary.enable.
```

**The trust file** gains, when `boundary.enable` (and, under §7's option (B),
only when the §4.4 non-root-equivalence assertions pass):

```nix
boundary = { store_uid = cfg.boundary.uid; push = cfg.boundary.push; };
```

**NixOS.**

```nix
users.users.priors = {
  isSystemUser = true;
  uid = cfg.boundary.uid;
  group = "priors";
  home = cfg.boundary.home;
  createHome = true;          # 0700 priors:priors
  shell = pkgs.shadow + "/bin/nologin";
};
users.groups.priors = { gid = cfg.boundary.gid; members = [ config.username ]; };

systemd.tmpfiles.rules = [
  "d ${cfg.boundary.storeRoot} 0755 root root -"
  "d ${cfg.boundary.home} 0700 priors priors -"
  "d ${cfg.boundary.home}/.ssh 0700 priors priors -"
];

# One socket and one template service per store (personal; work on a work profile).
systemd.sockets."priors-store-${id}" = {
  wantedBy = [ "sockets.target" ];
  socketConfig = {
    ListenStream = "/run/priors-store/${id}.sock";
    SocketUser = "root";
    SocketGroup = "priors";
    SocketMode = "0660";
    Accept = true;
    RemoveOnStop = true;
    DirectoryMode = "0755";
  };
};
systemd.services."priors-store-${id}@" = {
  serviceConfig = {
    User = "priors";
    Group = "priors";
    ExecStart = "${priors} store serve ${name}";   # name: personal | work
    StandardInput = "socket";
    StandardOutput = "socket";
    StandardError = "journal";
    UMask = "0027";
    NoNewPrivileges = true;
    ProtectSystem = "strict";
    ReadWritePaths = [ checkoutPath ];
    ReadOnlyPaths = [ cfg.boundary.home ];
    ProtectHome = true;            # the account home is outside /home
    PrivateTmp = true;
    PrivateDevices = true;
    RestrictAddressFamilies = [ "AF_UNIX" "AF_INET" "AF_INET6" ];
    TimeoutSec = "90s";
  };
};
```

**Activation: clone as `priors`, never adopt.** The script runs after
`users`/tmpfiles, once per store, and is idempotent:

```sh
store=${checkoutPath}
if [ ! -e "$store" ]; then
  tmp=$(runuser -u priors -- mktemp -d ${cfg.boundary.storeRoot}/.clone.XXXXXX)
  if runuser -u priors -- env -i HOME=${cfg.boundary.home} \
       timeout 180 git clone --quiet -c core.sharedRepository=0640 ${remote} "$tmp/repo"; then
    runuser -u priors -- git -C "$tmp/repo" config user.name  "priors (${config.networking.hostName})"
    runuser -u priors -- git -C "$tmp/repo" config user.email "priors@${config.networking.hostName}"
    runuser -u priors -- git -C "$tmp/repo" config core.sharedRepository 0640
    chmod -R g-w,o-rwx "$tmp/repo"
    mv -T "$tmp/repo" "$store"
  else
    echo "priors: cloning ${remote} as priors failed (is the deploy key in place?)" >&2
  fi
  rmdir "$tmp" 2>/dev/null || true
fi
owner=$(stat -c %U "$store")
[ "$owner" = priors ] || echo "priors: $store is owned by $owner, not priors: refusing to adopt it" >&2
```

The clone leaves the default branch tracking `origin` with a fetched
remote-tracking ref, which the push gate needs. The checkout's `.git/config`
is written only by root and `priors`.

**The deploy key.**
`${cfg.boundary.home}/.ssh/id_ed25519`, 0600, `priors:priors`, provisioned out
of the Nix store (an agenix or sops secret with `owner = "priors"`, or by hand).
Register it on the store remote with write access.

**home-manager** (`home/ai/priors/default.nix`), when `boundary.enable`:

```nix
programs.git.settings.safe.directory = [ personalStore.path ] ++ lib.optional work workStore.path;
# drop home.activation.priorsPersonalStore (the home clone): the store now lives in storeRoot
```

**nix-darwin.**

```nix
users.knownUsers = [ "priors" ];
users.knownGroups = [ "priors" ];
users.users.priors = {
  uid = cfg.boundary.uid; gid = cfg.boundary.gid;
  home = cfg.boundary.home; createHome = true;
  shell = "/usr/bin/false"; isHidden = true;
};
users.groups.priors = { gid = cfg.boundary.gid; members = [ config.username ]; };

launchd.daemons."priors-store-${id}".serviceConfig = {
  UserName = "priors";
  GroupName = "priors";
  ProgramArguments = [ priors "store" "serve" name ];
  Sockets.Listener = {
    SockPathName = "/var/run/priors-store/${id}.sock";
    SockPathMode = 432;   # 0660
    SockType = "stream";
  };
  inetdCompatibility.Wait = false;
  Umask = 23;             # 0027
  StandardErrorPath = "/var/log/priors-store-${id}.log";
};
```

- *Directories.* `/var/run/priors-store` (0755 root) and the store root are
  made by an activation script; `system.activationScripts.postActivation` runs
  the same clone script with `sudo -u priors`.
- *Socket group.* launchd creates the socket as root, and its group follows the
  directory, which the activation creates `root:priors`. An activation step
  `chgrp priors` then covers it.
- *Darwin residual.* No `ProtectSystem`-style sandbox; the `__RESTRICT` binary
  and the fixed argv are what hold.

**The NixOS VM test**, `nixos/core/priors-store-test.nix`, is wired in
`flake-modules/development.nix`'s `isLinux` checks as `priors-store-boundary`.
It imports the priors module with a stub home-manager user (or `options.nix`
plus the module, as `steam-console-idle` does), then sets:

- `priors.boundary.enable = true`;
- a local bare repo as the remote, created in `testScript` and cloned through
  the activation script with `file://` (`GIT_ALLOW_PROTOCOL=file`);
- users `alice` (the agent's uid, in group `priors`) and `priors`.

```python
machine.wait_for_unit("multi-user.target")
store = "/var/lib/priors-store/test-store"
# 1. The kernel refuses the agent's writes (#284 acceptance 1).
for cmd in [
    f"echo x > {store}/facts/x.md",
    f"cp /etc/hostname {store}/facts/y.md",
    f"sed -i s/a/b/ {store}/facts/existing.md",
    f"git -C {store} commit --allow-empty -m forged",
]:
    out = machine.fail(f"runuser -u alice -- sh -c '{cmd}' 2>&1")
    assert "Permission denied" in out or "Read-only" in out or "insufficient permission" in out, out
# 2. Reads work unchanged as the agent uid (acceptance 3).
machine.succeed(f"runuser -u alice -- cat {store}/facts/existing.md")
machine.succeed(f"runuser -u alice -- git -c safe.directory={store} -C {store} log --oneline")
machine.succeed("runuser -u alice -- priors list --all")
# 3. priors add succeeds through the store service, with its gates (acceptance 2).
machine.succeed("runuser -u alice -- sh -c 'cd /tmp/repo && printf body | priors add --name vm-fact "
                "--description d --type project --scope global --session s --stdin'")
machine.succeed(f"test $(stat -c %U {store}/_global/vm-fact.md) = priors")
machine.succeed(f"git -c safe.directory={store} -C {store} log -1 --format=%B | grep -q 'Priors-Caller-Uid: '")
# 4. A fact the gates refuse is refused by the service too.
machine.fail("runuser -u alice -- sh -c 'printf AKIAIOSFODNN7EXAMPLE | priors add --name leak "
             "--description d --type project --scope global --session s --stdin'")
# 5. The socket is not open to others.
machine.fail("runuser -u nobody -- socat - UNIX-CONNECT:/run/priors-store/test-store.sock </dev/null")
```

The test's trust file sets `[boundary] push = false`, so it needs no network.
The fake remote proves the commit path; the push path is covered by priors' own
e2e test over its fake ssh remote (`cmd/priors/store_e2e_test.go`).

## 11. Rollout, follow-ups and residuals

**Rollout.**

1. Land priors with `[boundary]` support (this change).
2. nix-config:
   - the account, the layout and the service;
   - the deploy key provisioned;
   - `safe.directory` set;
   - then `[boundary]` turned on.
3. Push any unpushed commits from the old `~/memory/personal`, then delete it.

Turning the switch on costs `import`, `lint --move-flagged` and `attest` on that
host until their service ops land. A store written from several hosts also
needs `sync` first.

**Follow-ups** (for the dispatcher to file):

- service ops `sync`, `edit`, `import`, `move-flagged` and `attest`;
- the file-tool heuristics under the boundary (the `SubagentHandback` refusals);
- moving the local layers under the store account;
- the privileged-group check, if the owner picks §7's option (C).

**Residuals.**

- *Root escalation* on a root-equivalent host (§7).
- *Gate 2 is client-side* (§6).
- *The state dir and `config.toml`* are owner-writable: an unreadable write to
  them is allowed under the boundary (§7).
- *The remote.* The agent's uid still holds the owner's ssh-agent and `gh`
  credentials. It can push to a store's remote directly, from a clone elsewhere.
  The boundary is the local checkout. On the remote, what binds is branch
  protection, the store's CI and §4.4's verdict job, which re-checks every
  attestation. The `sync` op re-runs the gates before it fast-forwards.
- *Obsidian* cannot write its vault state (§9).
- *darwin* has no service sandbox beyond the fixed argv and the restricted
  binary (§10).

## 12. Owner decisions

| # | question | options | recommendation |
|---|---|---|---|
| 1 | the entry point (§5) | socket service; sudo rule | socket service: §4.4 forbids `NOPASSWD` |
| 2 | hand edits (§9) | `priors edit` op; password-typed `sudo -u priors`; a separate writer login | the edit op (follow-up) plus sudo for repair |
| 3 | push and fetch credential (§9) | a per-store deploy key for `priors`; push as the owner | the deploy key |
| 4 | the state dir and config under the boundary (§7) | allow unreadable writes as a residual; keep strict for them; move the local layers under the account | the residual now, the move later |
| 5 | root-equivalent hosts (§7) | (A) switch on wherever the account is deployed; (B) only where §4.4's assertions pass; (C) (A) plus a privileged-group check in priors | (A) |

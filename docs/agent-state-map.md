# Agent-state map

Four vocabularies say what an agent is doing, and none match. This page maps
them onto houston's run states, the reconciled vocabulary houston already uses
to put every run on one card. A tool that shows or acts on agent state can read
this table instead of re-deriving the mapping.

Each row is one houston run state. Reading across a row:

- **hookyard canonical event(s)**: the events that lead to the run state. The
  path is `canonicalEventMap` and `fromEnvelope` (houston `hook/envelope.go`),
  then `apply` (`hook/hook.go`) for the hook state.
- **houston hook state(s)**: the coarse state `apply` writes, which
  `FromHookState` (`runs/state.go`) folds into the run state.
- **tmux-og state(s)**: the `@claude_status` first word that `FromClaudeStatus`
  reads as this run state. tmux-og's priority order uses the same words.
- **dispatcher bus state(s)**: the `body.state` values that `FromCrewState`
  reads as this run state.

`unmapped` means no function in the sources above produces that value for that
column.

| Run state | hookyard canonical event(s) | houston hook state(s) | tmux-og state(s) | dispatcher bus state(s) |
| --- | --- | --- | --- | --- |
| `thinking` | `prompt_submit`; `post_tool`; `session_start` with source `compact` (unless the run was waiting before compaction); pi's canonical `turn_end` (native `agent_before_settle`) unless the session is `waiting` | `thinking` | unmapped | unmapped |
| `running` | `pre_tool` | `tool-running` | `processing`, `denied` | `working`, `answered` |
| `blocked` | none canonical; engine-scoped `claude-code:Notification` with type `permission_prompt` or `elicitation_dialog` | `waiting:permission` | `waiting` | `blocked` |
| `compacting` | `pre_compact` | `compacting` | `compacting` | unmapped |
| `review` | unmapped | unmapped | unmapped | `pr_open` |
| `done` | none canonical; session end is engine-scoped: pi `session_shutdown` (not a reload), `codex:SessionEnd`, `cursor:sessionEnd`, `claude-code:SessionEnd` | `ended` | unmapped | `done`, `reaped` |
| `failed` | unmapped | unmapped | `error` | `failed`, `exited` |
| `idle` | `session_start` without compact; `turn_end` on claude-code, codex and cursor; pi `agent_settled` | `starting`, `waiting`, `idle` (`idle` is never written by a real hook) | `done`, `idle`, `interrupted`, and any other or empty value | none explicit; only unknown values reach it |

Notes on the rows:

- **`blocked` is reached through `claude-code:Notification` only.** That event
  is not canonical, so no engine-neutral event can make a run blocked. The
  `waiting` hook state (a turn that ended on a question) becomes `idle` in
  `FromHookState`; houston's `runFromSessionView` promotes it to `blocked`. That
  function is outside the sources read for this table, so the promotion is not
  mapped here.
- **`turn_end` means two houston events.** On claude-code, codex and cursor it
  becomes `Stop`, which writes `waiting` and so `idle`. On pi, the canonical
  `turn_end` (native `agent_before_settle`) becomes houston's internal `TurnEnd`,
  which writes `thinking` unless the session is already `waiting`. Only pi's
  `agent_settled` becomes `Stop`.
- **`done` has no canonical source.** The session-end events are engine-scoped,
  as `internal/vocab/vocab.go` documents. Pi's `session_shutdown` with reason
  `reload` is dropped on purpose, so a reload does not end the session.
- **`done` in tmux-og is `idle`, not `done`.** `FromClaudeStatus` reads the
  `@claude_status` word `done` (written on `Stop`) as `idle`, because the session
  is still alive. Do not read tmux-og's `done` as a finished run.
- **`answered` is not a bus state in `bus.go`.** `FromCrewState` reads it as
  `running`; the `State` constants in `crew/internal/bus/bus.go` do not declare it.

## Values with no counterpart

These values have no equivalent in another vocabulary, or fold into a broader
run state and lose their meaning there.

| Value | Vocabulary | What it maps to | Why it matters |
| --- | --- | --- | --- |
| `denied` | tmux-og | `running` | Written on `PermissionDenied`, the auto-mode classifier's refusal. The turn continues, so it is not `blocked`. Houston has no hook state for it. |
| `interrupted` | tmux-og | `idle` | Shell-only: it comes from a transcript-tail scrape, not from any Go producer. Interrupting is a deliberate user action, so it must not raise a badge. |
| `done` | tmux-og | `idle` | Stop-time turn end, not a run end. See the note above. |
| `reaped` | dispatcher | `done` | Posted only by `crew reap`. |
| `migrated` | dispatcher | `idle` (falls through to the default) | Terminal in `bus.go`'s `Terminal()`, but `FromCrewState` has no case for it. The gap is in houston's mapping, not in the bus. |
| `exited` | dispatcher | `failed` | A worker that exited without a `done`. |
| `turn_outcome` (`completed`, `error`, `aborted`) | hookyard record, pi only | unmapped | pi's native run outcome. It is a record field, not a state, and houston reads no outcome from it. |
| `waiting` hook state | houston hook | `idle` | Promoted to `blocked` only in houston's `runFromSessionView`, which is not mapped here. |

Dispatcher states describe a **worker's lifecycle**, from dispatch through
`pr_open` to `done`, not an agent's turn. A worker can be `blocked` while its
agent is idle at a prompt, and `done` says nothing about whether the agent is
still generating output. Treat the dispatcher column as a lifecycle signal
beside the turn states, not as a synonym for them.

## Sources

Each source was read from the default branch at the commit below. hookyard
sources are the worktree's base commit.

- `houston:hook/state.go@ae778b3b`
- `houston:hook/hook.go@ae778b3b`
- `houston:hook/envelope.go@ae778b3b`
- `houston:runs/state.go@ae778b3b`
- `tmux-og:picker/agentstate/agentstate.go@6dfbe6c2`
- `dispatcher:crew/internal/bus/bus.go@5e8c2ebe`
- `hookyard:internal/vocab/vocab.go@d2e4a82c`
- `hookyard:pkg/envelope/envelope.go@d2e4a82c`

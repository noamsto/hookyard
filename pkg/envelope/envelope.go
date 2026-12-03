// Package envelope turns each engine's native hook payload into one
// normalized shape hookyard's handlers read regardless of which engine sent
// it (docs/design/hookyard.md §7).
package envelope

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/noamsto/hookyard/internal/vocab"
)

// Envelope is the normalized shape every handler reads. Fields keep the
// engine-native json.RawMessage shapes rather than map[string]any: a
// map[string]any round-trip reorders keys and re-marshals a large integer in
// exponent form, which would break the "nothing is reshaped" promise below
// for tool_input and native without any fixture catching it
// (internal/render/orderedjson.go makes the same call for the same reason).
type Envelope struct {
	Engine         vocab.Engine               `json:"engine"`
	CanonicalEvent string                     `json:"canonical_event"`
	NativeEvent    string                     `json:"native_event"`
	SessionID      string                     `json:"session_id"`
	Cwd            string                     `json:"cwd"`
	Protocol       string                     `json:"protocol"`
	ToolName       string                     `json:"tool_name"`
	ToolInput      json.RawMessage            `json:"tool_input,omitempty"`
	Native         map[string]json.RawMessage `json:"native"`
}

// ErrUnknownEngine means none of Detect's discriminators matched.
// Detect never guesses an engine: a wrong guess would point a guard's
// tool-name branch at the wrong vocabulary, and a fail-open router would
// then abstain on every call on that engine forever with nothing visible to
// say why.
var ErrUnknownEngine = errors.New("envelope: unknown engine")

// Detect identifies which engine sent a payload from field presence alone,
// checked in this stated order:
//
//  1. cursor_version present -> Cursor
//  2. prompt_id or effort present -> Claude Code
//  3. turn_id present -> Codex
//  4. pi_version present -> Pi
//  5. conversationId or workspacePaths present -> agy
//  6. both hookEventName and hook_event_name present, and cursor_version
//     absent -> Cursor (Grok-native; grok-PreToolUse.json)
//
// Rules 5 and 6 sit after the original four so a payload that already
// matches one of those stays on that engine. Neither new key set appears in
// a previously committed fixture under docs/design/fixtures/hook-payloads/.
//
// "Present" means the key exists and is not JSON null: a null discriminator
// is an absent value, not evidence of an engine.
//
// The order is load-bearing only if the rules ever overlap. Across the
// captured fixtures they are disjoint, so first-match-wins picks the same
// engine any order would; an engine that later grows another's discriminator
// would silently be claimed by whichever rule sits higher.
//
// pi_version is unlike the other three discriminators: Pi sends no version
// field of its own, so this key is one hookyard's own bridge injects into
// every payload it authors, not one read off the engine (§7). It is still
// safe as a rule 4 fallthrough because every path that resolves the value
// lands on a non-empty string: cmd/hookyard's piVersion falls back to
// "unknown" at install time, and the bridge falls back again at emit time.
//
// Known residual: Claude Code does not send prompt_id or effort on every
// event. The live 2.1.272 SessionStart capture carries neither, so Detect
// returns ErrUnknownEngine for it; cmd/hookyard's router recovers the engine
// from --registered-for in yard mode only, and records that it did (§12).
// Codex Stop is resolved at code-reading grade despite the missing capture:
// turn_id is required in Codex's own stop.command.input.schema.json at
// rust-v0.156.1 (§11.3). Codex SessionStart and Cursor SessionStart/Stop
// payloads remain uncaptured, so detection on those event kinds is
// unverified.
func Detect(native map[string]json.RawMessage) (vocab.Engine, error) {
	if present(native, "cursor_version") {
		return vocab.Cursor, nil
	}
	if present(native, "prompt_id") || present(native, "effort") {
		return vocab.ClaudeCode, nil
	}
	if present(native, "turn_id") {
		return vocab.Codex, nil
	}
	if present(native, "pi_version") {
		return vocab.Pi, nil
	}
	if present(native, "conversationId") || present(native, "workspacePaths") {
		return vocab.Agy, nil
	}
	if grokNative(native) {
		return vocab.Cursor, nil
	}
	return "", ErrUnknownEngine
}

// grokNative reports a Grok-native cursor payload: both event spellings, and
// no cursor_version. Legacy cursor is cursor_version alone
// (cursor-preToolUse.json). grok-PreToolUse.json has both names and neither
// version field.
func grokNative(native map[string]json.RawMessage) bool {
	return present(native, "hookEventName") && present(native, "hook_event_name") && !present(native, "cursor_version")
}

func present(native map[string]json.RawMessage, key string) bool {
	raw, ok := native[key]
	if !ok {
		return false
	}
	return string(raw) != "null"
}

// From builds the normalized envelope for one engine's raw payload.
//
// Legacy engines read hook_event_name, session_id, tool_name, and tool_input.
// agy reads hookEventName, conversationId, toolCall.name, and toolCall.args
// (agy-PreToolUse.json). A Grok-native payload stays on the cursor engine and
// reads hook_event_name, sessionId, toolName, and toolInput
// (grok-PreToolUse.json). After the tool name is normalized, tool_input gains
// the keys the guard reads. The engine executes agy's CommandLine and Path,
// and Grok's path, so a decoy guard key must not win: a non-empty CommandLine
// overwrites command, a non-empty Path overwrites file_path and path, and a
// non-empty Grok path overwrites file_path. An empty CommandLine does not
// create an empty command. command stays the shell key. The raw payload
// remains Native either way.
func From(engine vocab.Engine, native map[string]json.RawMessage) *Envelope {
	nativeEvent, sessionID, toolName, toolInput, cwdValue := shapeFields(engine, native)
	canonicalEvent, _ := vocab.InboundEvent(engine, nativeEvent)

	e := &Envelope{
		Engine:         engine,
		CanonicalEvent: canonicalEvent,
		NativeEvent:    nativeEvent,
		SessionID:      sessionID,
		Cwd:            cwdValue,
		Protocol:       vocab.Protocol(nativeEvent),
		ToolName:       toolName,
		ToolInput:      toolInput,
		Native:         native,
	}
	synthesizeShell(e, native)
	return e
}

// shapeFields reads the spellings this payload actually uses. agy and
// Grok-native do not send the legacy hook_event_name / session_id / tool_name
// / tool_input names, or they send them beside a second spelling.
func shapeFields(engine vocab.Engine, native map[string]json.RawMessage) (nativeEvent, sessionID, toolName string, toolInput json.RawMessage, cwdValue string) {
	switch engine {
	case vocab.Agy:
		nativeEvent = stringField(native, "hookEventName")
		sessionID = stringField(native, "conversationId")
		call := objectField(native, "toolCall")
		toolName = vocab.AgyInboundTool(stringField(call, "name"))
		toolInput = agyToolInput(toolName, objectField(call, "args"))
		// agy sends cwd. An empty cwd stays empty: this shape has no
		// workspace_roots fallback.
		cwdValue = stringField(native, "cwd")
	default:
		if grokNative(native) {
			nativeEvent = stringField(native, "hook_event_name")
			sessionID = stringField(native, "sessionId")
			toolName = vocab.GrokInboundTool(stringField(native, "toolName"))
			toolInput = grokToolInput(native["toolInput"])
			cwdValue = stringField(native, "cwd")
			return nativeEvent, sessionID, toolName, toolInput, cwdValue
		}
		nativeEvent = stringField(native, "hook_event_name")
		// Absent hook_event_name/session_id decode to "" via stringField: no
		// branch, no error.
		sessionID = stringField(native, "session_id")
		// session_id, not prompt_id/turn_id/generation_id: the legacy engines
		// send it, and the narrower per-engine id would leave the others
		// unhandled.
		toolName = vocab.InboundTool(engine, stringField(native, "tool_name"))
		// Passed through verbatim: Cursor's own tool_input.cwd == "" survives
		// as "". The fallback in cwd() below is envelope-level only.
		toolInput = native["tool_input"]
		cwdValue = cwd(native)
	}
	return nativeEvent, sessionID, toolName, toolInput, cwdValue
}

func objectField(obj map[string]json.RawMessage, key string) map[string]json.RawMessage {
	if len(obj) == 0 {
		return nil
	}
	raw, ok := obj[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// agyToolInput turns toolCall.args into the guard shape. The engine executes
// CommandLine and Path, so a decoy guard key must not win. A non-empty
// CommandLine overwrites command on a Bash call. When command is absent, the
// result is {"command": <CommandLine>} alone. An empty CommandLine does not
// create an empty command. A non-empty Path on a Read or Write overwrites
// file_path and path. An empty Path is not copied: an empty guard key looks
// like a call a guard can allow.
func agyToolInput(toolName string, args map[string]json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return nil
	}
	switch toolName {
	case "Bash":
		if stringField(args, "CommandLine") != "" {
			if !present(args, "command") {
				return append(append([]byte(`{"command":`), args["CommandLine"]...), '}')
			}
			args["command"] = args["CommandLine"]
		}
	case "Read", "Write":
		if path := args["Path"]; stringField(args, "Path") != "" {
			args["file_path"] = path
			args["path"] = path
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	return raw
}

// grokToolInput copies a non-empty toolInput.path onto file_path, overwriting
// a decoy file_path. The engine executes path. command stays the shell key.
// A payload with no path, or an empty path, is returned unchanged so its
// bytes stay the ones the engine sent.
func grokToolInput(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return raw
	}
	if stringField(obj, "path") == "" {
		return raw
	}
	obj["file_path"] = obj["path"]
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

// cwd implements §7's cwd fallback, in the order the design calls
// non-negotiable: a non-empty payload cwd always wins, on every engine.
// Cursor is the one engine that sends cwd: "" while putting the real path in
// workspace_roots[0], so only an empty payload cwd falls back to it. An
// absent, empty, or non-string-array workspace_roots leaves cwd at "" rather
// than indexing an empty slice: From has no error return, so it degrades
// instead of panicking. A panicking router exits 2, which Cursor treats as a
// BLOCK with stderr as the reason — a fail-closed crash where the design
// wants fail-open.
//
// Pi needs no workspace_roots-style fallback here: hookyard authors Pi's
// payload shape, and its bridge always populates ctx.cwd (verified live —
// no captured Pi event has an empty cwd), so the plain stringField read below
// already covers it without a Cursor-style second branch.
func cwd(native map[string]json.RawMessage) string {
	if c := stringField(native, "cwd"); c != "" {
		return c
	}
	roots, ok := native["workspace_roots"]
	if !ok {
		return ""
	}
	var list []string
	if err := json.Unmarshal(roots, &list); err != nil {
		return ""
	}
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// synthesizeShell fills tool_name/tool_input for Cursor's
// beforeShellExecution, whose command lives at the payload's top level
// rather than under tool_input. Left alone, a handler subscribed to
// cursor:beforeShellExecution — the narrower, permission-capable matcher a
// security guard would prefer (§7) — reads an empty tool name and silently
// abstains. This is translation, not invention: §7 establishes Cursor's
// shell-tool identifier is literally Shell, which maps to Bash, and the
// command string is copied verbatim; the raw payload including the
// top-level command and sandbox stays in Native regardless.
//
// Only beforeShellExecution is fixture-backed; afterShellExecution may nest
// its command differently, so the guard conditions below degrade to no
// synthesis rather than a hollow one whenever they don't hold exactly.
//
// Pi has no analogue of this function to write, and that is a consequence of
// the same fact as the cwd note above rather than an oversight: hookyard
// authors Pi's payload shape, so tool_call always carries tool_name and
// tool_input directly — there is no split protocol event whose command lives
// somewhere else to reconstruct.
func synthesizeShell(e *Envelope, native map[string]json.RawMessage) {
	if e.Protocol != "shell" {
		return
	}
	if present(native, "tool_name") {
		return
	}
	if present(native, "tool_input") {
		return
	}
	command := stringField(native, "command")
	if command == "" {
		// An empty command with tool_name synthesized to "Bash" is strictly
		// worse than leaving both alone: an empty tool_name makes a guard
		// abstain, but an empty command inside a well-formed-looking call
		// can make it ALLOW.
		return
	}
	// native["command"] is already a json.RawMessage holding a valid quoted
	// JSON string, so its bytes are reused directly rather than re-marshalled,
	// copying the command verbatim.
	e.ToolName = "Bash"
	e.ToolInput = append(append([]byte(`{"command":`), native["command"]...), '}')
}

// PiOutcome reads pi's native outcome (completed|error|aborted) off the
// payload's turn_end/agent_before_settle field (D2, docs/design/hookyard.md
// §11.2). It is pi-only because hookyard authors pi's payload shape; an
// outcome key on another engine's payload is not ours to interpret.
func (e *Envelope) PiOutcome() string {
	if e.Engine != vocab.Pi {
		return ""
	}
	return stringField(e.Native, "outcome")
}

// StopHookActive reads the native loop-bound flag on turn_end
// (D3, docs/design/hookyard.md §11.2, §11.3), with an engine-dependent
// default: pi's bridge caps its own continuations and hookyard authors pi's
// payload, so a missing stop_hook_active safely reads "not yet continued"
// (false). On Claude Code and Codex, hookyard's own rule is the only bound
// on the loop — Codex has no engine-side cap at all, and Claude Code only a
// warn-and-override backstop (CLAUDE_CODE_STOP_HOOK_BLOCK_CAP) — and both
// engines' Stop schemas make stop_hook_active required, so an unreadable
// value must fail toward settling (true) rather than toward an unbounded
// forced continuation. pi's native per-turn turn_end payload never carries
// this field. agy's Stop reads continuationActive (agy-Stop.json): JSON true
// and false return themselves, and a missing, null, or non-bool value reads
// false, leaving renderTurnEnd free to print. Grok's native Stop — cursor
// engine, canonical turn_end, native event exactly "Stop" — reads
// stopHookActive. JSON true and false return themselves. A missing, null,
// or non-bool value returns true, so an unreadable flag settles instead of
// forcing another continuation. Lowercase native "stop" and the snake_case
// key stop_hook_active are not read. Every other engine and event reads
// false.
func (e *Envelope) StopHookActive() bool {
	var unreadable bool
	key := "stop_hook_active"
	switch {
	case e.Engine == vocab.Pi:
		unreadable = false
	case (e.Engine == vocab.ClaudeCode || e.Engine == vocab.Codex) && e.CanonicalEvent == vocab.TurnEnd:
		unreadable = true
	case e.Engine == vocab.Agy && e.CanonicalEvent == vocab.TurnEnd:
		// agy-Stop.json's loop bound is continuationActive. Missing, null,
		// and non-bool read false, so a missing key leaves renderTurnEnd
		// free to print.
		unreadable = false
		key = "continuationActive"
	case e.Engine == vocab.Cursor && e.CanonicalEvent == vocab.TurnEnd && e.NativeEvent == "Stop":
		// Grok's native Stop loop bound is stopHookActive. Missing, null,
		// and non-bool settle, so an unreadable flag does not force another
		// continuation. Lowercase "stop" and stop_hook_active are not read.
		unreadable = true
		key = "stopHookActive"
	default:
		return false
	}
	raw, ok := e.Native[key]
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return unreadable
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return unreadable
	}
	return b
}

func stringField(native map[string]json.RawMessage, key string) string {
	raw, ok := native[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// maxPayload is §4's inbound cap, counted as raw bytes read including any
// trailing newline an engine appends.
const maxPayload = 1 << 20 // 1 MiB

// ErrTooLarge means the payload exceeded maxPayload. Decode refuses it
// outright rather than truncating and re-parsing, which would change the
// meaning of the JSON.
var ErrTooLarge = errors.New("envelope: payload exceeds 1 MiB cap")

// ReadPayload reads one native hook payload from r under the same cap Decode
// enforces, so a caller that must decode the bytes more than once (stdin can
// be read only once) never reads past it.
func ReadPayload(r io.Reader) ([]byte, error) {
	// Read one byte past the cap: a reader that just stops at maxPayload
	// cannot tell an exactly-at-limit payload from an over-limit one.
	raw, err := io.ReadAll(io.LimitReader(r, maxPayload+1))
	if err != nil {
		return nil, fmt.Errorf("envelope: reading payload: %w", err)
	}
	if len(raw) > maxPayload {
		return nil, ErrTooLarge
	}
	return raw, nil
}

// Decode reads one native hook payload from r, detects its engine, and
// normalizes it. r is an io.Reader rather than os.Stdin: cmd/hookyard/main.go's
// route stays a stub, so a cap wired to the process's stdin would have
// nothing testable.
func Decode(r io.Reader) (*Envelope, error) {
	raw, err := ReadPayload(r)
	if err != nil {
		return nil, err
	}
	native, err := decodeBytes(raw)
	if err != nil {
		return nil, err
	}
	engine, err := Detect(native)
	if err != nil {
		return nil, err
	}
	return From(engine, native), nil
}

// DecodeAs normalizes raw as engine's payload without consulting Detect. It
// exists only for a caller that already knows the engine from somewhere
// Detect cannot see (§12: yard-mode Claude Code's --registered-for).
func DecodeAs(raw []byte, engine vocab.Engine) (*Envelope, error) {
	native, err := decodeBytes(raw)
	if err != nil {
		return nil, err
	}
	return From(engine, native), nil
}

func decodeBytes(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) > maxPayload {
		return nil, ErrTooLarge
	}
	var native map[string]json.RawMessage
	if err := json.Unmarshal(raw, &native); err != nil {
		return nil, fmt.Errorf("envelope: decoding payload: %w", err)
	}
	if native == nil {
		// json.Unmarshal([]byte("null"), &m) sets m to nil with no error, so
		// the top-level JSON literal null needs its own check; a JSON array
		// or string already fails to unmarshal into this map type above.
		return nil, fmt.Errorf("envelope: payload is not a JSON object")
	}
	return native, nil
}

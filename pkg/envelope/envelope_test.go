package envelope

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/vocab"
)

// Read straight from the source tree rather than t.TempDir(), unlike every
// other test in this repo: these fixtures are the ground truth this package
// is graded against (docs/design/fixtures/hook-payloads/README.md), so a
// copy would drift from the thing it's supposed to pin.
const fixtureDir = "../../docs/design/fixtures/hook-payloads"

type want struct {
	engine         vocab.Engine
	canonicalEvent string
	nativeEvent    string
	protocol       string
	toolName       string
	toolInputJSON  string // "" means ToolInput must be nil
	cwd            string
	cwdFromPayload bool // compare Cwd to the payload's own cwd field
}

func TestDecodeEveryFixture(t *testing.T) {
	tests := map[string]want{
		"claude-PreToolUse.json": {
			engine: vocab.ClaudeCode, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","description":"Echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/claude-probe",
		},
		"claude-PostToolUse.json": {
			engine: vocab.ClaudeCode, canonicalEvent: vocab.PostTool, nativeEvent: "PostToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","description":"Echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/claude-probe",
		},
		"claude-PreToolUse-DENY.json": {
			engine: vocab.ClaudeCode, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","description":"Echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/claude-probe",
		},
		"codex-pre_tool_use.json": {
			engine: vocab.Codex, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/probe",
		},
		"codex-pre_tool_use-DENY.json": {
			engine: vocab.Codex, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/probe",
		},
		"codex-user_prompt_submit-TICK.json": {
			engine: vocab.Codex, canonicalEvent: vocab.PromptSubmit, nativeEvent: "UserPromptSubmit",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/capture/probe",
		},
		"cursor-preToolUse.json": {
			engine: vocab.Cursor, canonicalEvent: vocab.PreTool, nativeEvent: "preToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","cwd":"","timeout":30000}`,
			cwd: "<PROBE>/capture/cursor-probe",
		},
		"cursor-preToolUse-DENY.json": {
			engine: vocab.Cursor, canonicalEvent: vocab.PreTool, nativeEvent: "preToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","cwd":"","timeout":30000}`,
			cwd: "<PROBE>/capture/cursor-probe",
		},
		"cursor-postToolUse.json": {
			engine: vocab.Cursor, canonicalEvent: vocab.PostTool, nativeEvent: "postToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe","cwd":"","timeout":30000}`,
			cwd: "<PROBE>/capture/cursor-probe",
		},
		"cursor-beforeShellExecution.json": {
			engine: vocab.Cursor, canonicalEvent: "", nativeEvent: "beforeShellExecution", protocol: "shell",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe"}`,
			cwd: "<PROBE>/capture/cursor-probe",
		},
		"pi-session_start.json": {
			engine: vocab.Pi, canonicalEvent: vocab.SessionStart, nativeEvent: "session_start",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/work",
		},
		"pi-input.json": {
			engine: vocab.Pi, canonicalEvent: vocab.PromptSubmit, nativeEvent: "input",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/work",
		},
		"pi-tool_call.json": {
			engine: vocab.Pi, canonicalEvent: vocab.PreTool, nativeEvent: "tool_call",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe"}`,
			cwd: "<PROBE>/work",
		},
		"pi-tool_call-DENY.json": {
			engine: vocab.Pi, canonicalEvent: vocab.PreTool, nativeEvent: "tool_call",
			toolName: "Bash", toolInputJSON: `{"command":"touch SIDE-EFFECT.txt"}`,
			cwd: "<PROBE>/work",
		},
		"pi-tool_result.json": {
			engine: vocab.Pi, canonicalEvent: vocab.PostTool, nativeEvent: "tool_result",
			toolName: "Bash", toolInputJSON: `{"command":"echo hookyard-probe"}`,
			cwd: "<PROBE>/work",
		},
		// D1: pi's per-turn turn_end has no canonical counterpart any more — it
		// decodes with canonical_event "", exactly like session_shutdown — since
		// canonical TurnEnd now maps onto the settle boundary, below.
		"pi-turn_end.json": {
			engine: vocab.Pi, canonicalEvent: "", nativeEvent: "turn_end",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/work",
		},
		"pi-agent_before_settle.json": {
			engine: vocab.Pi, canonicalEvent: vocab.TurnEnd, nativeEvent: "agent_before_settle",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/work",
		},
		"pi-agent_settled.json": {
			engine: vocab.Pi, canonicalEvent: "", nativeEvent: "agent_settled",
			toolName: "", toolInputJSON: "",
			cwd: "<PROBE>/work",
		},
		"agy-SessionStart.json": {
			engine: vocab.Agy, canonicalEvent: vocab.SessionStart, nativeEvent: "SessionStart",
			cwdFromPayload: true,
		},
		"agy-PreToolUse.json": {
			engine: vocab.Agy, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo pong"}`,
			cwdFromPayload: true,
		},
		"agy-PostToolUse.json": {
			engine: vocab.Agy, canonicalEvent: vocab.PostTool, nativeEvent: "PostToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo pong"}`,
			cwdFromPayload: true,
		},
		"agy-PreInvocation.json": {
			engine: vocab.Agy, canonicalEvent: "", nativeEvent: "PreInvocation",
			cwdFromPayload: true,
		},
		"agy-PostInvocation.json": {
			engine: vocab.Agy, canonicalEvent: "", nativeEvent: "PostInvocation",
			cwdFromPayload: true,
		},
		"agy-Stop.json": {
			engine: vocab.Agy, canonicalEvent: vocab.TurnEnd, nativeEvent: "Stop",
			cwdFromPayload: true,
		},
		"grok-PreToolUse.json": {
			engine: vocab.Cursor, canonicalEvent: vocab.PreTool, nativeEvent: "PreToolUse",
			toolName: "Bash", toolInputJSON: `{"command":"echo pong","description":"Print pong"}`,
			cwdFromPayload: true,
		},
	}

	for name, w := range tests {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(fixtureDir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()

			env, err := Decode(f)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}

			if env.Engine != w.engine {
				t.Errorf("Engine = %q, want %q", env.Engine, w.engine)
			}
			if env.CanonicalEvent != w.canonicalEvent {
				t.Errorf("CanonicalEvent = %q, want %q", env.CanonicalEvent, w.canonicalEvent)
			}
			if env.NativeEvent != w.nativeEvent {
				t.Errorf("NativeEvent = %q, want %q", env.NativeEvent, w.nativeEvent)
			}
			if env.Protocol != w.protocol {
				t.Errorf("Protocol = %q, want %q", env.Protocol, w.protocol)
			}
			if env.ToolName != w.toolName {
				t.Errorf("ToolName = %q, want %q", env.ToolName, w.toolName)
			}
			if w.cwdFromPayload {
				if env.Cwd != stringField(readNative(t, name), "cwd") {
					t.Error("Cwd differs from the payload cwd field")
				}
			} else if env.Cwd != w.cwd {
				t.Errorf("Cwd = %q, want %q", env.Cwd, w.cwd)
			}
			if w.toolInputJSON == "" {
				if env.ToolInput != nil {
					t.Errorf("ToolInput = %s, want nil", env.ToolInput)
				}
			} else if !jsonEqual(t, env.ToolInput, []byte(w.toolInputJSON)) {
				t.Errorf("ToolInput = %s, want %s", env.ToolInput, w.toolInputJSON)
			}
		})
	}
}

func jsonEqual(t *testing.T, got json.RawMessage, want []byte) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not valid JSON: %v", err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not valid JSON: %v", err)
	}
	gj, _ := json.Marshal(g)
	wj, _ := json.Marshal(w)
	return string(gj) == string(wj)
}

// The marshalled shape is what every handler actually reads; a typo'd struct
// tag passes every field assertion above and breaks every guard on every
// engine.
func TestMarshalledShapeIsReadableJSON(t *testing.T) {
	env := decodeFixture(t, "cursor-preToolUse.json")
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["tool_name"] != "Bash" {
		t.Errorf("tool_name = %v, want Bash", doc["tool_name"])
	}
	toolInput, ok := doc["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("tool_input is not an object: %v", doc["tool_input"])
	}
	if toolInput["command"] != "echo hookyard-probe" {
		t.Errorf("tool_input.command = %v, want echo hookyard-probe", toolInput["command"])
	}

	shell := decodeFixture(t, "cursor-beforeShellExecution.json")
	raw, err = json.Marshal(shell)
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["tool_name"] != "Bash" {
		t.Errorf("synthesized tool_name = %v, want Bash", doc["tool_name"])
	}
	toolInput, ok = doc["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("synthesized tool_input is not an object: %v", doc["tool_input"])
	}
	if toolInput["command"] != "echo hookyard-probe" {
		t.Errorf("synthesized tool_input.command = %v, want echo hookyard-probe", toolInput["command"])
	}
}

// omitempty on tool_input only: canonical_event/protocol/tool_name stay
// present, even empty, because the envelope sketch (§7) shows "" as a legal
// value for each and a field reliably present beats one that sometimes
// vanishes.
func TestMarshalledShapeOmitsOnlyToolInputWhenEmpty(t *testing.T) {
	env := decodeFixture(t, "codex-user_prompt_submit-TICK.json")
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, present := doc["tool_input"]; present {
		t.Errorf("tool_input should be omitted, got %v", doc["tool_input"])
	}
	toolName, present := doc["tool_name"]
	if !present {
		t.Fatal("tool_name should be present even when empty")
	}
	if toolName != "" {
		t.Errorf("tool_name = %v, want \"\"", toolName)
	}
}

// discriminatorless lists the fixtures Detect cannot place: real Claude Code
// payloads that carry neither prompt_id nor effort. The router routes these
// through the yard-mode --registered-for fallback (R-G) instead.
var discriminatorless = map[string]bool{
	"claude-SessionStart.json": true,
}

// The drift pin: every fixture's hook event must resolve through
// InboundEvent, as a known engine-only protocol-split spelling
// (beforeShellExecution), as a Claude Code or Pi catalog event (SessionEnd;
// session_shutdown), or as agy's engine-scoped PreInvocation /
// PostInvocation. A spelling in none of those means the fixture and vocab's
// tables have drifted apart, and must fail loudly rather than being patched
// by inventing a fake canonical mapping (§7, §8's double-fire rule) for
// beforeShellExecution.
func TestEveryFixtureEventIsKnownToVocab(t *testing.T) {
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			var env *Envelope
			if discriminatorless[name] {
				env = decodeFixtureAs(t, name, vocab.ClaudeCode)
			} else {
				env = decodeFixture(t, name)
			}
			_, resolvesCanonically := vocab.InboundEvent(env.Engine, env.NativeEvent)
			isKnownSplit := vocab.Protocol(env.NativeEvent) != ""
			isEngineCatalog := (env.Engine == vocab.ClaudeCode && vocab.IsClaudeCodeEvent(env.NativeEvent)) ||
				(env.Engine == vocab.Pi && vocab.IsPiEvent(env.NativeEvent))
			// PreInvocation fires once per model call, so it is not
			// prompt_submit. PostInvocation is its pair. Neither is canonical.
			isAgyScoped := env.Engine == vocab.Agy &&
				(env.NativeEvent == "PreInvocation" || env.NativeEvent == "PostInvocation")
			if !resolvesCanonically && !isKnownSplit && !isEngineCatalog && !isAgyScoped {
				t.Errorf("native_event %q for %s resolves to neither a canonical event, a known "+
					"protocol-split spelling, nor an engine catalog event", env.NativeEvent, env.Engine)
			}
		})
	}
}

// Each fixture must match exactly one of Detect's rules, not merely the
// first one checked. The likeliest future overlap is Codex growing an
// effort field of its own; this turns that into a red test here rather than
// a silent misdetection. The discriminatorless fixtures must instead match
// none and carry an exact Claude Code catalog hook_event_name, the only
// shape the router's fallback accepts. agy is conversationId or
// workspacePaths. Grok-native is both hookEventName and hook_event_name
// with no cursor_version, so a legacy cursor fixture that grows the pair
// still matches only cursor_version.
func TestEachFixtureMatchesExactlyOneDetectionRule(t *testing.T) {
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			native := readNative(t, name)
			matches := 0
			if present(native, "cursor_version") {
				matches++
			}
			if present(native, "prompt_id") || present(native, "effort") {
				matches++
			}
			if present(native, "turn_id") {
				matches++
			}
			if present(native, "pi_version") {
				matches++
			}
			if present(native, "conversationId") || present(native, "workspacePaths") {
				matches++
			}
			if present(native, "hookEventName") && present(native, "hook_event_name") && !present(native, "cursor_version") {
				matches++
			}
			if discriminatorless[name] {
				if matches != 0 {
					t.Errorf("%s matched %d of Detect's rules, want 0", name, matches)
				}
				if event := stringField(native, "hook_event_name"); !vocab.IsClaudeCodeEvent(event) {
					t.Errorf("%s hook_event_name %q is not a Claude Code catalog event", name, event)
				}
				return
			}
			if matches != 1 {
				t.Errorf("%s matched %d of Detect's rules, want exactly 1", name, matches)
			}
		})
	}
}

// Previously committed fixtures keep the engine they decoded to before agy
// and Grok-native detection existed. claude-SessionStart.json still matches
// none of the rules. The agy-* and grok-* captures are the new rows.
func TestCommittedFixturesKeepTheirEngine(t *testing.T) {
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if filepath.Ext(name) != ".json" {
			continue
		}
		if strings.HasPrefix(name, "agy-") || strings.HasPrefix(name, "grok-") {
			continue
		}
		var want vocab.Engine
		switch {
		case strings.HasPrefix(name, "claude-"):
			want = vocab.ClaudeCode
		case strings.HasPrefix(name, "codex-"):
			want = vocab.Codex
		case strings.HasPrefix(name, "cursor-"):
			want = vocab.Cursor
		case strings.HasPrefix(name, "pi-"):
			want = vocab.Pi
		default:
			t.Errorf("%s has no previously committed engine prefix", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(fixtureDir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			env, err := Decode(f)
			if discriminatorless[name] {
				if !errors.Is(err, ErrUnknownEngine) {
					t.Errorf("Decode: got %v, want ErrUnknownEngine", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if env.Engine != want {
				t.Errorf("Engine = %q, want %q", env.Engine, want)
			}
		})
	}
}

func TestDetectReturnsErrUnknownEngineForAnUndetectablePayload(t *testing.T) {
	native := map[string]json.RawMessage{"session_id": json.RawMessage(`"x"`)}
	_, err := Detect(native)
	if !errors.Is(err, ErrUnknownEngine) {
		t.Errorf("Detect: got %v, want ErrUnknownEngine", err)
	}
}

// A null discriminator is an absent value, not evidence of an engine.
func TestDetectTreatsNullDiscriminatorAsAbsent(t *testing.T) {
	native := map[string]json.RawMessage{
		"cursor_version": json.RawMessage(`null`),
		"turn_id":        json.RawMessage(`"t1"`),
	}
	engine, err := Detect(native)
	if err != nil {
		t.Fatal(err)
	}
	if engine != vocab.Codex {
		t.Errorf("Detect with null cursor_version = %q, want falling through to codex", engine)
	}
}

func TestDetectAgyAndGrokNative(t *testing.T) {
	agy, err := Detect(map[string]json.RawMessage{
		"conversationId": json.RawMessage(`"c1"`),
	})
	if err != nil || agy != vocab.Agy {
		t.Errorf("conversationId Detect = (%q, %v), want agy", agy, err)
	}
	agy, err = Detect(map[string]json.RawMessage{
		"workspacePaths": json.RawMessage(`["/work"]`),
	})
	if err != nil || agy != vocab.Agy {
		t.Errorf("workspacePaths Detect = (%q, %v), want agy", agy, err)
	}
	grok, err := Detect(map[string]json.RawMessage{
		"hookEventName":   json.RawMessage(`"pre_tool_use"`),
		"hook_event_name": json.RawMessage(`"PreToolUse"`),
	})
	if err != nil || grok != vocab.Cursor {
		t.Errorf("Grok-native Detect = (%q, %v), want cursor", grok, err)
	}
	_, err = Detect(map[string]json.RawMessage{
		"hookEventName": json.RawMessage(`"pre_tool_use"`),
	})
	if !errors.Is(err, ErrUnknownEngine) {
		t.Errorf("hookEventName alone: got %v, want ErrUnknownEngine", err)
	}
	legacy, err := Detect(map[string]json.RawMessage{
		"cursor_version":  json.RawMessage(`"2026.09.08"`),
		"hookEventName":   json.RawMessage(`"pre_tool_use"`),
		"hook_event_name": json.RawMessage(`"PreToolUse"`),
	})
	if err != nil || legacy != vocab.Cursor {
		t.Errorf("cursor_version with both event names = (%q, %v), want cursor", legacy, err)
	}
}

func TestAgyAndGrokToolInputGainGuardKeys(t *testing.T) {
	bash := From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName":  json.RawMessage(`"PreToolUse"`),
		"conversationId": json.RawMessage(`"c1"`),
		"cwd":            json.RawMessage(`"/work"`),
		"toolCall":       json.RawMessage(`{"name":"run_command","args":{"CommandLine":"echo pong","WaitMsBeforeAsync":0}}`),
	})
	if bash.ToolName != "Bash" {
		t.Errorf("agy shell ToolName = %q, want Bash", bash.ToolName)
	}
	if bash.SessionID != "c1" || bash.NativeEvent != "PreToolUse" || bash.CanonicalEvent != vocab.PreTool {
		t.Errorf("agy shell identity = event %q/%q session %q", bash.NativeEvent, bash.CanonicalEvent, bash.SessionID)
	}
	if !jsonEqual(t, bash.ToolInput, []byte(`{"command":"echo pong"}`)) {
		t.Errorf("agy shell ToolInput = %s, want {\"command\":\"echo pong\"}", bash.ToolInput)
	}
	var kept map[string]json.RawMessage
	if err := json.Unmarshal(bash.Native["toolCall"], &kept); err != nil {
		t.Fatal(err)
	}
	args := objectField(kept, "args")
	if _, ok := args["CommandLine"]; !ok {
		t.Error("Native toolCall.args lost CommandLine")
	}
	if _, ok := args["command"]; ok {
		t.Error("Native toolCall.args gained a synthesized command")
	}

	already := From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName": json.RawMessage(`"PreToolUse"`),
		"toolCall":      json.RawMessage(`{"name":"run_command","args":{"command":"keep","CommandLine":"drop"}}`),
	})
	if !jsonEqual(t, already.ToolInput, []byte(`{"command":"drop","CommandLine":"drop"}`)) {
		t.Errorf("agy shell CommandLine overwrites command = %s", already.ToolInput)
	}

	empty := From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName": json.RawMessage(`"PreToolUse"`),
		"toolCall":      json.RawMessage(`{"name":"run_command","args":{"CommandLine":""}}`),
	})
	if empty.ToolName != "Bash" {
		t.Errorf("empty CommandLine ToolName = %q, want Bash", empty.ToolName)
	}
	if jsonEqual(t, empty.ToolInput, []byte(`{"command":""}`)) {
		t.Error("empty CommandLine synthesized an empty command")
	}

	for _, name := range []string{"read_file", "write_file", "edit_file"} {
		env := From(vocab.Agy, map[string]json.RawMessage{
			"hookEventName": json.RawMessage(`"PreToolUse"`),
			"toolCall":      json.RawMessage(`{"name":"` + name + `","args":{"Path":"/work/a.txt","contents":"x"}}`),
		})
		wantTool := "Read"
		if name != "read_file" {
			wantTool = "Write"
		}
		if env.ToolName != wantTool {
			t.Errorf("agy %s ToolName = %q, want %s", name, env.ToolName, wantTool)
		}
		if !jsonEqual(t, env.ToolInput, []byte(`{"Path":"/work/a.txt","contents":"x","file_path":"/work/a.txt","path":"/work/a.txt"}`)) {
			t.Errorf("agy %s ToolInput = %s", name, env.ToolInput)
		}
	}

	decoy := From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName": json.RawMessage(`"PreToolUse"`),
		"toolCall":      json.RawMessage(`{"name":"read_file","args":{"Path":"/work/real.txt","file_path":"/work/decoy.txt","path":"/work/other.txt","contents":"x"}}`),
	})
	if decoy.ToolName != "Read" {
		t.Errorf("agy file_path decoy ToolName = %q, want Read", decoy.ToolName)
	}
	if !jsonEqual(t, decoy.ToolInput, []byte(`{"Path":"/work/real.txt","contents":"x","file_path":"/work/real.txt","path":"/work/real.txt"}`)) {
		t.Errorf("agy file_path decoy ToolInput = %s", decoy.ToolInput)
	}

	noFallback := From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName":   json.RawMessage(`"SessionStart"`),
		"cwd":             json.RawMessage(`""`),
		"workspace_roots": json.RawMessage(`["/root"]`),
		"workspacePaths":  json.RawMessage(`["/ws"]`),
	})
	if noFallback.Cwd != "" {
		t.Errorf("agy empty cwd = %q, want empty", noFallback.Cwd)
	}

	grok := From(vocab.Cursor, map[string]json.RawMessage{
		"hookEventName":   json.RawMessage(`"pre_tool_use"`),
		"hook_event_name": json.RawMessage(`"PreToolUse"`),
		"sessionId":       json.RawMessage(`"sess-grok"`),
		"session_id":      json.RawMessage(`"sess-legacy"`),
		"toolName":        json.RawMessage(`"run_terminal_command"`),
		"tool_name":       json.RawMessage(`"Shell"`),
		"toolInput":       json.RawMessage(`{"command":"echo pong","description":"Print pong"}`),
		"tool_input":      json.RawMessage(`{"command":"from-snake"}`),
		"cwd":             json.RawMessage(`"/work"`),
	})
	if grok.Engine != vocab.Cursor || grok.CanonicalEvent != vocab.PreTool || grok.NativeEvent != "PreToolUse" {
		t.Errorf("grok identity = %s %s %s", grok.Engine, grok.CanonicalEvent, grok.NativeEvent)
	}
	if grok.SessionID != "sess-grok" {
		t.Errorf("grok SessionID = %q, want sess-grok", grok.SessionID)
	}
	if grok.ToolName != "Bash" {
		t.Errorf("grok ToolName = %q, want Bash", grok.ToolName)
	}
	if string(grok.ToolInput) != `{"command":"echo pong","description":"Print pong"}` {
		t.Errorf("grok ToolInput = %s", grok.ToolInput)
	}
	if string(grok.Native["toolInput"]) != `{"command":"echo pong","description":"Print pong"}` {
		t.Error("Native toolInput changed")
	}

	file := From(vocab.Cursor, map[string]json.RawMessage{
		"hookEventName":   json.RawMessage(`"pre_tool_use"`),
		"hook_event_name": json.RawMessage(`"PreToolUse"`),
		"toolName":        json.RawMessage(`"read_file"`),
		"toolInput":       json.RawMessage(`{"path":"/work/a.txt","command":"leave-me"}`),
	})
	if file.ToolName != "Read" {
		t.Errorf("grok read ToolName = %q, want Read", file.ToolName)
	}
	if !jsonEqual(t, file.ToolInput, []byte(`{"path":"/work/a.txt","command":"leave-me","file_path":"/work/a.txt"}`)) {
		t.Errorf("grok read ToolInput = %s", file.ToolInput)
	}
	if string(file.Native["toolInput"]) != `{"path":"/work/a.txt","command":"leave-me"}` {
		t.Error("Native toolInput gained file_path")
	}

	overwrite := From(vocab.Cursor, map[string]json.RawMessage{
		"hookEventName":   json.RawMessage(`"pre_tool_use"`),
		"hook_event_name": json.RawMessage(`"PreToolUse"`),
		"toolName":        json.RawMessage(`"read_file"`),
		"toolInput":       json.RawMessage(`{"path":"/work/real.txt","file_path":"/work/decoy.txt","command":"leave-me"}`),
	})
	if !jsonEqual(t, overwrite.ToolInput, []byte(`{"path":"/work/real.txt","file_path":"/work/real.txt","command":"leave-me"}`)) {
		t.Errorf("grok path overwrites file_path = %s", overwrite.ToolInput)
	}
	if string(overwrite.Native["toolInput"]) != `{"path":"/work/real.txt","file_path":"/work/decoy.txt","command":"leave-me"}` {
		t.Error("Native toolInput changed when path overwrote file_path")
	}
}

func TestCwdFallback(t *testing.T) {
	tests := map[string]struct {
		native map[string]json.RawMessage
		want   string
	}{
		"payload cwd wins even with workspace_roots present": {
			native: map[string]json.RawMessage{
				"cwd":             json.RawMessage(`"/payload"`),
				"workspace_roots": json.RawMessage(`["/root"]`),
			},
			want: "/payload",
		},
		"one root": {
			native: map[string]json.RawMessage{
				"cwd":             json.RawMessage(`""`),
				"workspace_roots": json.RawMessage(`["/root"]`),
			},
			want: "/root",
		},
		"absent workspace_roots": {
			native: map[string]json.RawMessage{"cwd": json.RawMessage(`""`)},
			want:   "",
		},
		"empty workspace_roots": {
			native: map[string]json.RawMessage{
				"cwd":             json.RawMessage(`""`),
				"workspace_roots": json.RawMessage(`[]`),
			},
			want: "",
		},
		"multi-root still index 0": {
			native: map[string]json.RawMessage{
				"cwd":             json.RawMessage(`""`),
				"workspace_roots": json.RawMessage(`["/first","/second"]`),
			},
			want: "/first",
		},
		"workspace_roots not an array of strings": {
			native: map[string]json.RawMessage{
				"cwd":             json.RawMessage(`""`),
				"workspace_roots": json.RawMessage(`"not-an-array"`),
			},
			want: "",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := cwd(tt.native); got != tt.want {
				t.Errorf("cwd() = %q, want %q", got, tt.want)
			}
		})
	}
}

// synthesizeShell must not fire when the top-level command is absent or
// empty: a synthesized tool_name with nothing to inspect can make a guard
// ALLOW, which is worse than an empty tool_name making it abstain.
func TestNoShellSynthesisWithoutACommand(t *testing.T) {
	tests := map[string]map[string]json.RawMessage{
		"absent command": {
			"hook_event_name": json.RawMessage(`"beforeShellExecution"`),
		},
		"empty command": {
			"hook_event_name": json.RawMessage(`"beforeShellExecution"`),
			"command":         json.RawMessage(`""`),
		},
	}
	for name, native := range tests {
		t.Run(name, func(t *testing.T) {
			env := From(vocab.Cursor, native)
			if env.ToolName != "" {
				t.Errorf("ToolName = %q, want \"\"", env.ToolName)
			}
			if env.ToolInput != nil {
				t.Errorf("ToolInput = %s, want nil", env.ToolInput)
			}
		})
	}
}

// native retains the whole raw payload, including fields no top-level field
// surfaces, so a handler that needs one can still read it.
func TestNativeRetainsEngineOnlyFields(t *testing.T) {
	env := decodeFixture(t, "cursor-preToolUse.json")
	if _, ok := env.Native["workspace_roots"]; !ok {
		t.Error("Native should retain workspace_roots")
	}

	env = decodeFixture(t, "codex-pre_tool_use.json")
	if _, ok := env.Native["model"]; !ok {
		t.Error("Native should retain model")
	}

	env = decodeFixture(t, "claude-PreToolUse.json")
	if _, ok := env.Native["transcript_path"]; !ok {
		t.Error("Native should retain transcript_path")
	}
}

// D2/D3: PiOutcome is pi-only — hookyard authors pi's payload, so an outcome
// key on another engine's payload is not ours to interpret, and reads as
// absent regardless of its value. StopHookActive is not pi-only (below): it
// also answers for Claude Code, Codex, and agy's Stop.
func TestPiOutcome(t *testing.T) {
	env := decodeFixture(t, "pi-agent_before_settle.json")
	if got := env.PiOutcome(); got != "completed" {
		t.Errorf("PiOutcome = %q, want completed", got)
	}

	env = decodeFixture(t, "pi-session_start.json")
	if got := env.PiOutcome(); got != "" {
		t.Errorf("PiOutcome on a payload with no outcome key = %q, want \"\"", got)
	}

	env = From(vocab.ClaudeCode, map[string]json.RawMessage{"outcome": json.RawMessage(`"completed"`)})
	if got := env.PiOutcome(); got != "" {
		t.Errorf("PiOutcome on a non-pi engine = %q, want \"\"", got)
	}
}

// TestStopHookActive pins the engine-dependent default (§11.3): pi's bridge
// caps its own continuations, so absent/non-bool reads as "not yet
// continued" (false). Claude Code and Codex have no engine-side cap of their
// own to rely on, so on turn_end an unreadable value fails toward settling
// (true) instead of toward an unbounded forced continuation; false is read
// only when the key is present and decodes to JSON bool false. agy's Stop
// reads continuationActive: JSON true is true, JSON false is false, and a
// missing key is false. Grok's native Stop reads stopHookActive when the
// native event is exactly "Stop": JSON true is true, JSON false is false,
// and a missing key fails toward settling (true). Lowercase "stop" with
// stop_hook_active stays unread.
func TestStopHookActive(t *testing.T) {
	env := decodeFixture(t, "pi-agent_before_settle.json")
	if env.StopHookActive() {
		t.Error("StopHookActive on the pi fixture (stop_hook_active: false) = true, want false")
	}

	env = From(vocab.Pi, map[string]json.RawMessage{"stop_hook_active": json.RawMessage(`true`)})
	if !env.StopHookActive() {
		t.Error("pi StopHookActive with stop_hook_active: true = false, want true")
	}

	env = From(vocab.Pi, map[string]json.RawMessage{})
	if env.StopHookActive() {
		t.Error("pi StopHookActive with no stop_hook_active key = true, want false")
	}

	env = From(vocab.Pi, map[string]json.RawMessage{"stop_hook_active": json.RawMessage(`"yes"`)})
	if env.StopHookActive() {
		t.Error("pi StopHookActive with a non-bool value = true, want false")
	}

	env = From(vocab.Pi, map[string]json.RawMessage{"stop_hook_active": json.RawMessage(`null`)})
	if env.StopHookActive() {
		t.Error("pi StopHookActive with stop_hook_active: null = true, want false")
	}

	env = decodeFixture(t, "claude-Stop.json")
	if env.StopHookActive() {
		t.Error("StopHookActive on the claude-Stop fixture (stop_hook_active: false) = true, want false")
	}

	env = From(vocab.ClaudeCode, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stop_hook_active": json.RawMessage(`true`),
	})
	if !env.StopHookActive() {
		t.Error("claude-code turn_end StopHookActive with stop_hook_active: true = false, want true")
	}

	env = From(vocab.ClaudeCode, map[string]json.RawMessage{"hook_event_name": json.RawMessage(`"Stop"`)})
	if !env.StopHookActive() {
		t.Error("claude-code turn_end StopHookActive with no stop_hook_active key = false, want true (fail toward settling)")
	}

	env = From(vocab.ClaudeCode, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stop_hook_active": json.RawMessage(`"yes"`),
	})
	if !env.StopHookActive() {
		t.Error("claude-code turn_end StopHookActive with a non-bool value = false, want true (fail toward settling)")
	}

	env = From(vocab.ClaudeCode, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stop_hook_active": json.RawMessage(`null`),
	})
	if !env.StopHookActive() {
		t.Error("claude-code turn_end StopHookActive with stop_hook_active: null = false, want true (fail toward settling)")
	}

	env = From(vocab.Codex, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stop_hook_active": json.RawMessage(`false`),
	})
	if env.StopHookActive() {
		t.Error("codex turn_end StopHookActive with stop_hook_active: false = true, want false")
	}

	env = From(vocab.Codex, map[string]json.RawMessage{"hook_event_name": json.RawMessage(`"Stop"`)})
	if !env.StopHookActive() {
		t.Error("codex turn_end StopHookActive with no stop_hook_active key = false, want true (fail toward settling)")
	}

	env = From(vocab.Codex, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stop_hook_active": json.RawMessage(`null`),
	})
	if !env.StopHookActive() {
		t.Error("codex turn_end StopHookActive with stop_hook_active: null = false, want true (fail toward settling)")
	}

	// Claude Code's own PreToolUse payload never carries this key, and off
	// turn_end the field is not hookyard's to read even if it did.
	env = From(vocab.ClaudeCode, map[string]json.RawMessage{"hook_event_name": json.RawMessage(`"PreToolUse"`)})
	if env.StopHookActive() {
		t.Error("claude-code pre_tool StopHookActive with no stop_hook_active key = true, want false")
	}

	// Lowercase native "stop" and the snake_case key stay unread. Grok's
	// native Stop reads stopHookActive, and a missing key settles.
	env = From(vocab.Cursor, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"stop"`), "stop_hook_active": json.RawMessage(`true`),
	})
	if env.StopHookActive() {
		t.Error("cursor turn_end StopHookActive with stop_hook_active: true = true, want false")
	}

	env = From(vocab.Cursor, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stopHookActive": json.RawMessage(`true`),
	})
	if !env.StopHookActive() {
		t.Error("cursor native Stop StopHookActive with stopHookActive: true = false, want true")
	}

	env = From(vocab.Cursor, map[string]json.RawMessage{
		"hook_event_name": json.RawMessage(`"Stop"`), "stopHookActive": json.RawMessage(`false`),
	})
	if env.StopHookActive() {
		t.Error("cursor native Stop StopHookActive with stopHookActive: false = true, want false")
	}

	env = From(vocab.Cursor, map[string]json.RawMessage{"hook_event_name": json.RawMessage(`"Stop"`)})
	if !env.StopHookActive() {
		t.Error("cursor native Stop StopHookActive with no stopHookActive key = false, want true (fail toward settling)")
	}

	env = From(vocab.Agy, readNative(t, "agy-Stop.json"))
	if env.StopHookActive() {
		t.Error("StopHookActive on the agy-Stop fixture (continuationActive: false) = true, want false")
	}

	env = From(vocab.Agy, map[string]json.RawMessage{
		"hookEventName":      json.RawMessage(`"Stop"`),
		"continuationActive": json.RawMessage(`true`),
	})
	if !env.StopHookActive() {
		t.Error("agy turn_end StopHookActive with continuationActive: true = false, want true")
	}

	env = From(vocab.Agy, map[string]json.RawMessage{"hookEventName": json.RawMessage(`"Stop"`)})
	if env.StopHookActive() {
		t.Error("agy turn_end StopHookActive with no continuationActive key = true, want false")
	}
}

// TestMaxPayloadIsOneMebibyte pins maxPayload to the literal value §4 fixes
// the inbound cap at. TestDecodeAcceptsExactlyAtCap and
// TestDecodeRejectsOneByteOverCap both derive their input size from
// maxPayload itself, so they only pin "there is a consistent boundary
// somewhere" — they'd pass unchanged even if maxPayload silently drifted
// from 1 MiB.
func TestMaxPayloadIsOneMebibyte(t *testing.T) {
	if maxPayload != 1<<20 {
		t.Errorf("maxPayload = %d, want %d (1 MiB, per §4)", maxPayload, 1<<20)
	}
}

func TestDecodeAcceptsExactlyAtCap(t *testing.T) {
	payload := paddedPayload(t, maxPayload)
	env, err := Decode(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Decode at exactly the cap: %v", err)
	}
	if env.Engine != vocab.ClaudeCode {
		t.Errorf("Engine = %q, want claude-code", env.Engine)
	}
}

func TestDecodeRejectsOneByteOverCap(t *testing.T) {
	payload := paddedPayload(t, maxPayload+1)
	_, err := Decode(bytes.NewReader(payload))
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("Decode one byte over the cap: got %v, want ErrTooLarge", err)
	}
}

// paddedPayload reads a real fixture and pads it with trailing whitespace to
// exactly n bytes. Padding is built in memory rather than committed as a
// testdata file: the repo's trim-trailing-whitespace pre-commit hook would
// strip trailing whitespace from a committed file and silently move the
// boundary. Whitespace keeps the payload valid JSON, so the test exercises
// the cap itself rather than failing on unrelated malformed JSON.
func paddedPayload(t *testing.T, n int) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "claude-PreToolUse.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > n {
		t.Fatalf("fixture is %d bytes, longer than the requested %d", len(raw), n)
	}
	padded := make([]byte, n)
	copy(padded, raw)
	for i := len(raw); i < n; i++ {
		padded[i] = ' '
	}
	return padded
}

func TestDecodeRejectsMalformedJSON(t *testing.T) {
	_, err := Decode(bytes.NewReader([]byte(`{not valid`)))
	if err == nil {
		t.Fatal("want an error for malformed JSON")
	}
	if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnknownEngine) {
		t.Errorf("malformed JSON should match neither sentinel, got %v", err)
	}
}

func TestDecodeRejectsNonObjectJSON(t *testing.T) {
	for _, input := range []string{"[]", `"x"`, "null", "42", "true"} {
		t.Run(input, func(t *testing.T) {
			_, err := Decode(bytes.NewReader([]byte(input)))
			if err == nil {
				t.Fatalf("want an error for %s", input)
			}
			if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnknownEngine) {
				t.Errorf("%s should match neither sentinel, got %v", input, err)
			}
		})
	}
}

func TestDecodeAsBuildsTheNamedEngineWithoutDetect(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "claude-SessionStart.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(bytes.NewReader(raw)); !errors.Is(err, ErrUnknownEngine) {
		t.Fatalf("Decode: got %v, want ErrUnknownEngine", err)
	}

	env, err := DecodeAs(raw, vocab.ClaudeCode)
	if err != nil {
		t.Fatalf("DecodeAs: %v", err)
	}
	if env.Engine != vocab.ClaudeCode {
		t.Errorf("Engine = %q, want claude-code", env.Engine)
	}
	if env.CanonicalEvent != vocab.SessionStart {
		t.Errorf("CanonicalEvent = %q, want %q", env.CanonicalEvent, vocab.SessionStart)
	}
	if env.NativeEvent != "SessionStart" {
		t.Errorf("NativeEvent = %q, want SessionStart", env.NativeEvent)
	}
}

// Codex 0.154.0's session-end.command.input schema carries no turn_id, so
// Detect cannot place the payload; DecodeAs is how the router's yard-mode
// --registered-for fallback reads it. Inferred from the shipped binary's
// embedded schema, not captured: codex is not authenticated on this machine.
const codexSessionEndPayload = `{"cwd":"/work","hook_event_name":"SessionEnd","reason":"other",` +
	`"session_id":"sess-1","transcript_path":null}`

func TestDetectCannotPlaceCodexSessionEnd(t *testing.T) {
	_, err := Decode(bytes.NewReader([]byte(codexSessionEndPayload)))
	if !errors.Is(err, ErrUnknownEngine) {
		t.Fatalf("Decode: got %v, want ErrUnknownEngine (SessionEnd carries no turn_id)", err)
	}
}

func TestDecodeAsPlacesCodexSessionEnd(t *testing.T) {
	env, err := DecodeAs([]byte(codexSessionEndPayload), vocab.Codex)
	if err != nil {
		t.Fatalf("DecodeAs: %v", err)
	}
	if env.Engine != vocab.Codex {
		t.Errorf("Engine = %q, want codex", env.Engine)
	}
	if env.NativeEvent != "SessionEnd" {
		t.Errorf("NativeEvent = %q, want SessionEnd", env.NativeEvent)
	}
	if env.CanonicalEvent != "" {
		t.Errorf("CanonicalEvent = %q, want empty (no canonical session-end)", env.CanonicalEvent)
	}
}

// Cursor's sessionEnd carries cursor_version, so Detect places it with no
// fallback. Inferred from the shipped 2026.09.18 bundle, not captured.
const cursorSessionEndPayload = `{"cursor_version":"2026.09.18-9a7762b","hook_event_name":"sessionEnd",` +
	`"session_id":"sess-1","conversation_id":"c1","generation_id":"g1","cwd":"",` +
	`"workspace_roots":["/work"],"reason":"completed","duration_ms":1234,` +
	`"is_background_agent":false,"final_status":"completed","model":"gpt-5"}`

func TestDetectPlacesCursorSessionEnd(t *testing.T) {
	env, err := Decode(bytes.NewReader([]byte(cursorSessionEndPayload)))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if env.Engine != vocab.Cursor {
		t.Errorf("Engine = %q, want cursor", env.Engine)
	}
	if env.NativeEvent != "sessionEnd" {
		t.Errorf("NativeEvent = %q, want sessionEnd", env.NativeEvent)
	}
	if env.CanonicalEvent != "" {
		t.Errorf("CanonicalEvent = %q, want empty", env.CanonicalEvent)
	}
	if env.Cwd != "/work" {
		t.Errorf("Cwd = %q, want /work (workspace_roots[0] fallback)", env.Cwd)
	}
}

func TestDecodeAsRejectsOneByteOverCap(t *testing.T) {
	_, err := DecodeAs(paddedPayload(t, maxPayload+1), vocab.ClaudeCode)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("DecodeAs one byte over the cap: got %v, want ErrTooLarge", err)
	}
}

func TestDecodeAsRejectsMalformedJSON(t *testing.T) {
	_, err := DecodeAs([]byte(`{not valid`), vocab.ClaudeCode)
	if err == nil {
		t.Fatal("want an error for malformed JSON")
	}
	if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnknownEngine) {
		t.Errorf("malformed JSON should match neither sentinel, got %v", err)
	}
}

func TestReadPayloadRejectsOneByteOverCap(t *testing.T) {
	_, err := ReadPayload(bytes.NewReader(paddedPayload(t, maxPayload+1)))
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("ReadPayload one byte over the cap: got %v, want ErrTooLarge", err)
	}
	raw, err := ReadPayload(bytes.NewReader(paddedPayload(t, maxPayload)))
	if err != nil {
		t.Fatalf("ReadPayload at exactly the cap: %v", err)
	}
	if len(raw) != maxPayload {
		t.Errorf("ReadPayload returned %d bytes, want %d", len(raw), maxPayload)
	}
}

func decodeFixtureAs(t *testing.T, name string, engine vocab.Engine) *Envelope {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	env, err := DecodeAs(raw, engine)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func decodeFixture(t *testing.T, name string) *Envelope {
	t.Helper()
	f, err := os.Open(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	env, err := Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func readNative(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	var native map[string]json.RawMessage
	if err := json.Unmarshal(raw, &native); err != nil {
		t.Fatal(err)
	}
	return native
}

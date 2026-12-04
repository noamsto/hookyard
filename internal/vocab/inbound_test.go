package vocab

import "testing"

func TestBuildInboundToolsInvertsEveryRealEngineColumn(t *testing.T) {
	if _, err := buildInboundTools(nativeTools); err != nil {
		t.Fatalf("nativeTools should invert cleanly, got %v", err)
	}
}

// A builder that never checks for collisions would pass the happy-path test
// above too, so this asserts the failure directly.
func TestBuildInboundToolsReportsACollision(t *testing.T) {
	synthetic := map[Engine]map[string]string{
		Cursor: {"Write": "Write", "Edit": "Write"},
	}
	_, err := buildInboundTools(synthetic)
	if err == nil {
		t.Fatal("want an error for a non-injective column, got nil")
	}
}

func TestInboundToolMapsKnownNativesPerEngine(t *testing.T) {
	tests := []struct {
		engine Engine
		native string
		want   string
	}{
		{Codex, "Bash", "Bash"},
		{Codex, "apply_patch", "Write"},
		{Codex, "view_image", "Read"},
		{Cursor, "Read", "Read"},
		{Cursor, "Write", "Write"},
		{Cursor, "Shell", "Bash"},
		{Cursor, "Grep", "Grep"},
		{ClaudeCode, "Read", "Read"},
		{ClaudeCode, "Write", "Write"},
		{ClaudeCode, "Bash", "Bash"},
		{ClaudeCode, "Grep", "Grep"},
		{ClaudeCode, "Glob", "Glob"},
		{Pi, "read", "Read"},
		{Pi, "write", "Write"},
		{Pi, "bash", "Bash"},
		{Pi, "grep", "Grep"},
		{Pi, "find", "Glob"},
		{Agy, "read_file", "Read"},
		{Agy, "write_file", "Write"},
		{Agy, "run_command", "Bash"},
	}
	for _, tt := range tests {
		if got := InboundTool(tt.engine, tt.native); got != tt.want {
			t.Errorf("InboundTool(%s, %q) = %q, want %q", tt.engine, tt.native, got, tt.want)
		}
	}
}

// A native name hookyard has no mapping for must pass through unchanged, not
// vanish: dropping it would turn "no mapping" into "no tool at all".
func TestInboundToolPassesUnknownNativesThroughUnchanged(t *testing.T) {
	if got := InboundTool(Codex, "exec_command"); got != "exec_command" {
		t.Errorf("want the unknown native passed through unchanged, got %q", got)
	}
}

// Cursor's preToolUse and Claude Code's PreToolUse differ only in case.
// Grok-native payloads on the cursor engine use the PascalCase spelling, so
// both resolve for Cursor. Pi's tool_call still must not.
func TestInboundEventIsScopedPerEngine(t *testing.T) {
	if got, ok := InboundEvent(Cursor, "preToolUse"); !ok || got != PreTool {
		t.Errorf("Cursor preToolUse = (%q, %v), want (%q, true)", got, ok, PreTool)
	}
	if got, ok := InboundEvent(Cursor, "PreToolUse"); !ok || got != PreTool {
		t.Errorf("Cursor PreToolUse = (%q, %v), want (%q, true)", got, ok, PreTool)
	}
	if got, ok := InboundEvent(Cursor, "tool_call"); ok || got != "" {
		t.Errorf("InboundEvent(Cursor, tool_call) = (%q, %v), want (\"\", false)", got, ok)
	}
}

func TestCursorInboundAcceptsGrokPascalCase(t *testing.T) {
	tests := []struct {
		native string
		want   string
	}{
		{"SessionStart", SessionStart},
		{"UserPromptSubmit", PromptSubmit},
		{"PreToolUse", PreTool},
		{"PostToolUse", PostTool},
		{"PreCompact", PreCompact},
		{"Stop", TurnEnd},
	}
	for _, tt := range tests {
		if got, ok := InboundEvent(Cursor, tt.native); !ok || got != tt.want {
			t.Errorf("InboundEvent(Cursor, %q) = (%q, %v), want (%q, true)", tt.native, got, ok, tt.want)
		}
	}
}

func TestInboundEventAgyMirrorsNativeSpellings(t *testing.T) {
	tests := []struct {
		native string
		want   string
	}{
		{"SessionStart", SessionStart},
		{"PreToolUse", PreTool},
		{"PostToolUse", PostTool},
		{"Stop", TurnEnd},
	}
	for _, tt := range tests {
		if got, ok := InboundEvent(Agy, tt.native); !ok || got != tt.want {
			t.Errorf("InboundEvent(Agy, %q) = (%q, %v), want (%q, true)", tt.native, got, ok, tt.want)
		}
	}
	for _, native := range []string{"PreInvocation", "PostInvocation", "UserPromptSubmit", "PreCompact"} {
		if got, ok := InboundEvent(Agy, native); ok || got != "" {
			t.Errorf("InboundEvent(Agy, %q) = (%q, %v), want (\"\", false)", native, got, ok)
		}
	}
}

func TestGrokAndAgyInboundAliases(t *testing.T) {
	grok := []struct{ native, want string }{
		{"run_terminal_command", "Bash"},
		{"read_file", "Read"},
		{"search_replace", "Write"},
		{"StrReplace", "Write"},
		{"EditNotebook", "Write"},
		{"write", "Write"},
		{"hashline_edit", "Write"},
		{"grep", "Grep"},
		{"list_dir", "Glob"},
		{"Shell", "Bash"},
		{"Read", "Read"},
		{"Write", "Write"},
		{"Grep", "Grep"},
		{"unknown_tool", "unknown_tool"},
	}
	for _, tt := range grok {
		if got := GrokInboundTool(tt.native); got != tt.want {
			t.Errorf("GrokInboundTool(%q) = %q, want %q", tt.native, got, tt.want)
		}
		if !IsNormalizedTool(tt.want) && tt.native != "unknown_tool" {
			t.Errorf("GrokInboundTool(%q) = %q, not a normalized tool", tt.native, tt.want)
		}
	}
	agy := []struct{ native, want string }{
		{"run_command", "Bash"},
		{"read_file", "Read"},
		{"write_file", "Write"},
		{"edit_file", "Write"},
		{"search_web", "search_web"},
	}
	for _, tt := range agy {
		if got := AgyInboundTool(tt.native); got != tt.want {
			t.Errorf("AgyInboundTool(%q) = %q, want %q", tt.native, got, tt.want)
		}
	}
	// The outbound column and InboundTool stay injective. edit_file and the
	// Grok-only names are not nativeTools values, so they pass through there.
	if got := InboundTool(Agy, "edit_file"); got != "edit_file" {
		t.Errorf("InboundTool(Agy, edit_file) = %q, want edit_file", got)
	}
	if got := InboundTool(Cursor, "run_terminal_command"); got != "run_terminal_command" {
		t.Errorf("InboundTool(Cursor, run_terminal_command) = %q, want passthrough", got)
	}
	if got := NativeMatcher(Agy, []string{"Write"}); len(got) != 1 || got[0] != "write_file" {
		t.Errorf("NativeMatcher(Agy, Write) = %q, want [write_file]", got)
	}
	wantCursor := []string{"Shell", "Read", "Write", "Grep"}
	gotCursor := NativeMatcher(Cursor, []string{"Bash", "Read", "Write", "Grep"})
	if len(gotCursor) != len(wantCursor) {
		t.Fatalf("NativeMatcher(Cursor) = %q, want %q", gotCursor, wantCursor)
	}
	for i := range wantCursor {
		if gotCursor[i] != wantCursor[i] {
			t.Errorf("NativeMatcher(Cursor)[%d] = %q, want %q", i, gotCursor[i], wantCursor[i])
		}
	}
}

func TestInboundEventUnrecognizedNativeReturnsFalse(t *testing.T) {
	if got, ok := InboundEvent(Cursor, "beforeShellExecution"); ok || got != "" {
		t.Errorf("beforeShellExecution = (%q, %v), want (\"\", false)", got, ok)
	}
}

// D1: pi's settle boundary resolves to canonical TurnEnd; pi's per-turn
// turn_end has no canonical counterpart any more, so it must decode with
// canonical_event: "" instead of resolving to TurnEnd.
func TestInboundEventPiTurnEndRemap(t *testing.T) {
	if got, ok := InboundEvent(Pi, "agent_before_settle"); !ok || got != TurnEnd {
		t.Errorf("InboundEvent(Pi, agent_before_settle) = (%q, %v), want (%q, true)", got, ok, TurnEnd)
	}
	if got, ok := InboundEvent(Pi, "turn_end"); ok || got != "" {
		t.Errorf("InboundEvent(Pi, turn_end) = (%q, %v), want (\"\", false)", got, ok)
	}
}

func TestProtocol(t *testing.T) {
	tests := []struct {
		native string
		want   string
	}{
		{"beforeShellExecution", "shell"},
		{"afterShellExecution", "shell"},
		{"beforeMCPExecution", "mcp"},
		{"afterMCPExecution", "mcp"},
		{"beforeReadFile", "file"},
		{"afterFileEdit", "file"},
		{"beforeTabFileRead", "file"},
		{"afterTabFileEdit", "file"},
		{"preToolUse", ""}, // Cursor's deployed event, not protocol-split
	}
	for _, tt := range tests {
		if got := Protocol(tt.native); got != tt.want {
			t.Errorf("Protocol(%q) = %q, want %q", tt.native, got, tt.want)
		}
	}
}

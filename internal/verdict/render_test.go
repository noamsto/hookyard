package verdict

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/vocab"
)

func checkRendered(t *testing.T, name string, got Rendered, wantStdout string, wantEnforced, wantDelivered bool) {
	t.Helper()
	if string(got.Stdout) != wantStdout {
		t.Errorf("%s: stdout = %s, want %s", name, got.Stdout, wantStdout)
	}
	if wantStdout == "" && got.Stdout != nil {
		t.Errorf("%s: stdout is non-nil where nothing is printed", name)
	}
	if got.Enforced != wantEnforced {
		t.Errorf("%s: enforced = %v, want %v", name, got.Enforced, wantEnforced)
	}
	if got.AdviceDelivered != wantDelivered {
		t.Errorf("%s: advice delivered = %v, want %v", name, got.AdviceDelivered, wantDelivered)
	}
}

func TestRenderOnDecisionCapableEvents(t *testing.T) {
	cases := []struct {
		name      string
		in        Input
		stdout    string
		enforced  bool
		delivered bool
	}{
		{
			name: "claude-code abstain, no advice",
			in:   Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Abstain},
			// Nothing printed, and still enforced: abstain asks for nothing.
			enforced: true,
		},
		{
			name:     "claude-code allow",
			in:       Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Allow, Reason: "r"},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"r"}}`,
			enforced: true,
		},
		{
			name:     "claude-code ask",
			in:       Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Ask, Reason: "r"},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"r"}}`,
			enforced: true,
		},
		{
			name:     "claude-code deny",
			in:       Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny, Reason: "r"},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r"}}`,
			enforced: true,
		},
		{
			name:      "claude-code deny carrying advice",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:      "claude-code standalone advice",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "codex abstain",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Abstain},
			enforced: true,
		},
		{
			// Codex rejects an explicit allow by name, so printing nothing
			// leaves its own permission flow to run — not what allow asked for.
			name: "codex allow prints nothing, unenforced",
			in:   Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Allow, Reason: "r"},
		},
		{
			// §7: ask degrades to deny on Codex's binary channel, and a
			// rendered deny is enforced — Codex can and does act on it.
			name:     "codex ask degrades to deny, enforced",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Ask, Reason: "r"},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r — hookyard verdict was ask; Codex has no ask channel, so the call was denied"}}`,
			enforced: true,
		},
		{
			// Codex rejects a deny with an empty reason, so the degraded
			// reason must be non-empty even when the handler gave none.
			name:     "codex ask with no handler reason still gets a non-empty degraded reason",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Ask},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"hookyard verdict was ask; Codex has no ask channel, so the call was denied"}}`,
			enforced: true,
		},
		{
			name:     "codex deny",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny, Reason: "r"},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r"}}`,
			enforced: true,
		},
		{
			name:     "codex deny with an empty reason gets the fallback",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny},
			stdout:   `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"denied by hookyard handler"}}`,
			enforced: true,
		},
		{
			// PreToolUse is a decision slot and an advisory slot: the advisory
			// rides additionalContext in the same deny payload, the shape the
			// 0.156.1 deny+advice probe confirmed Codex acts on while still
			// delivering the advice.
			name:      "codex deny carries advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"r","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			// An abstain on PreToolUse carries no decision, only the advisory —
			// the same additionalContext-only shape SessionStart uses.
			name:      "codex standalone advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "cursor abstain",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Abstain},
			enforced: true,
		},
		{
			name:     "cursor allow",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Allow, Reason: "r"},
			stdout:   `{"permission":"allow","user_message":"r"}`,
			enforced: true,
		},
		{
			name:     "cursor ask",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Ask, Reason: "r"},
			stdout:   `{"permission":"ask","user_message":"r"}`,
			enforced: true,
		},
		{
			name:     "cursor deny",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Deny, Reason: "r"},
			stdout:   `{"permission":"deny","user_message":"r"}`,
			enforced: true,
		},
		{
			name:     "cursor deny with neither reason nor advice",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Deny},
			stdout:   `{"permission":"deny"}`,
			enforced: true,
		},
		{
			name:      "cursor deny joins reason and advice into the one text slot",
			in:        Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"permission":"deny","user_message":"r\n\na"}`,
			enforced:  true,
			delivered: true,
		},
		{
			// A decision slot carries advice only beside a rendered permission
			// (user_message), so standalone advice there is dropped rather than
			// claimed as delivered; session_start and post_tool are the
			// standalone slots (TestRenderAdvisoryOnlyEvents).
			name:     "cursor standalone advice is not delivered",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Abstain, Advice: "a"},
			enforced: true,
		},
		{
			name:      "cursor engine-scoped beforeShellExecution is decision-capable",
			in:        Input{Engine: vocab.Cursor, NativeEvent: "beforeShellExecution", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"permission":"deny","user_message":"r\n\na"}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "pi abstain",
			in:       Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Abstain},
			enforced: true,
		},
		{
			// Pi's decision channel is binary with no wire form for allow at
			// all: not blocking already is allow, so an explicit allow prints
			// nothing, same as Codex.
			name: "pi allow prints nothing, unenforced",
			in:   Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Allow, Reason: "r"},
		},
		{
			name:     "pi ask degrades to deny, enforced",
			in:       Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Ask, Reason: "r"},
			stdout:   `{"block":true,"reason":"r — hookyard verdict was ask; Pi has no ask channel, so the call was denied"}`,
			enforced: true,
		},
		{
			name:     "pi ask with no handler reason still gets a non-empty degraded reason",
			in:       Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Ask},
			stdout:   `{"block":true,"reason":"hookyard verdict was ask; Pi has no ask channel, so the call was denied"}`,
			enforced: true,
		},
		{
			name:     "pi deny",
			in:       Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Deny, Reason: "r"},
			stdout:   `{"block":true,"reason":"r"}`,
			enforced: true,
		},
		{
			name:     "pi deny with neither reason nor advice",
			in:       Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Deny},
			stdout:   `{"block":true}`,
			enforced: true,
		},
		{
			// Same shape as Cursor: one text slot, so reason and advice riding
			// together on a block are joined into it.
			name:      "pi deny joins reason and advice into the one reason field",
			in:        Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"block":true,"reason":"r\n\na"}`,
			enforced:  true,
			delivered: true,
		},
		{
			// An allow has no block to carry the advice, so it rides as a
			// standalone advisory instead, appended to the call's own tool
			// result (§11.1).
			name:      "pi allow carries the advice riding it as a standalone advisory",
			in:        Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Allow, Reason: "r", Advice: "a"},
			stdout:    `{"advisory":"a"}`,
			delivered: true,
		},
		{
			name:      "pi ask joins the degraded reason and advice",
			in:        Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Ask, Reason: "r", Advice: "a"},
			stdout:    `{"block":true,"reason":"r — hookyard verdict was ask; Pi has no ask channel, so the call was denied\n\na"}`,
			enforced:  true,
			delivered: true,
		},
		{
			// Abstain plus advice on pre_tool now has a standalone advisory
			// slot, appended to the call's own tool result the same as
			// session_start and post_tool's (TestRenderPiAdvisoryOnlyEvents),
			// even with no block.
			name:      "pi standalone advice is appended to the call's own tool result",
			in:        Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: Abstain, Advice: "a"},
			stdout:    `{"advisory":"a"}`,
			enforced:  true,
			delivered: true,
		},
	}

	for _, c := range cases {
		checkRendered(t, c.name, Render(c.in), c.stdout, c.enforced, c.delivered)
	}
}

func TestRenderOffADecisionSlotPrintsNothing(t *testing.T) {
	for _, engine := range vocab.Engines {
		if engine == vocab.ClaudeCode || engine == vocab.Codex {
			// Claude Code and Codex both have an advisory slot on post_tool:
			// see TestRenderAdvisoryOnlyEvents.
			continue
		}
		native, ok := vocab.NativeEvent(engine, vocab.PostTool)
		if !ok {
			t.Fatalf("%s has no native post_tool event", engine)
		}
		// Pi and Cursor have a post_tool advisory slot too, so the case that
		// prints nothing is their no-advice one; the advice cases are in
		// TestRenderPiAdvisoryOnlyEvents and TestRenderAdvisoryOnlyEvents.
		// agy post_tool's advice is overwriteResult.
		advice := "a"
		wantStdout := ""
		wantDelivered := false
		if engine == vocab.Pi || engine == vocab.Cursor {
			advice = ""
		}
		if engine == vocab.Agy {
			wantStdout = `{"overwriteResult":"a"}`
			wantDelivered = true
		}
		for _, v := range lattice {
			in := Input{Engine: engine, CanonicalEvent: vocab.PostTool, NativeEvent: native, Verdict: v, Reason: "r", Advice: advice}
			// Enforced is true only for abstain: any other verdict was computed
			// and cannot be acted on, which is what the record must show.
			checkRendered(t, fmt.Sprintf("%s post_tool %s", engine, v), Render(in), wantStdout, v == Abstain, wantDelivered)
		}
	}
}

func TestRenderAdvisoryOnlyEvents(t *testing.T) {
	cases := []struct {
		name      string
		in        Input
		stdout    string
		enforced  bool
		delivered bool
	}{
		{
			name:     "session_start abstain, no advice",
			in:       Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Abstain},
			enforced: true,
		},
		{
			name: "post_tool abstain, no advice",
			in:   Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain},
			// Abstain plus no advice asks for nothing, so it's enforced.
			enforced: true,
		},
		{
			// The wire shape the linked GitHub issue reproduces against.
			name:      "session_start abstain with advice",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:      "post_tool abstain with advice",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			// No decision channel here, so a computed deny is recorded
			// unenforced even though its advice still rides additionalContext —
			// and no permissionDecision leaks in, since there's nowhere for it.
			name:      "session_start deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			name:      "post_tool deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			// Reason has no channel here and must not leak into additionalContext
			// or anywhere else — a deliberate boundary, not an oversight.
			name: "session_start deny with reason only drops the reason silently",
			in:   Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Deny, Reason: "r"},
		},
		{
			name: "post_tool deny with reason only drops the reason silently",
			in:   Input{Engine: vocab.ClaudeCode, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Deny, Reason: "r"},
		},
		{
			name:      "codex session_start abstain with advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:      "codex prompt_submit abstain with advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PromptSubmit, NativeEvent: "UserPromptSubmit", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "codex session_start abstain, no advice",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Abstain},
			enforced: true,
		},
		{
			name:     "codex prompt_submit abstain, no advice",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PromptSubmit, NativeEvent: "UserPromptSubmit", Verdict: Abstain},
			enforced: true,
		},
		{
			name:      "codex session_start deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.SessionStart, NativeEvent: "SessionStart", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			name:      "codex prompt_submit deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PromptSubmit, NativeEvent: "UserPromptSubmit", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			name:      "codex post_tool abstain with advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "codex post_tool abstain, no advice",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain},
			enforced: true,
		},
		{
			name:      "codex post_tool deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			// SubagentStart has no canonical event, so it is reached only as the
			// engine-scoped codex:SubagentStart and carries canonical "".
			name:      "codex scoped SubagentStart abstain with advice",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: "", NativeEvent: "SubagentStart", Verdict: Abstain, Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SubagentStart","additionalContext":"a"}}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:     "codex scoped SubagentStart abstain, no advice",
			in:       Input{Engine: vocab.Codex, CanonicalEvent: "", NativeEvent: "SubagentStart", Verdict: Abstain},
			enforced: true,
		},
		{
			name:      "codex scoped SubagentStart deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Codex, CanonicalEvent: "", NativeEvent: "SubagentStart", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"hookSpecificOutput":{"hookEventName":"SubagentStart","additionalContext":"a"}}`,
			delivered: true,
		},
		{
			name:      "cursor session_start abstain with advice",
			in:        Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Abstain, Advice: "a"},
			stdout:    `{"additional_context":"a"}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:      "cursor post_tool abstain with advice",
			in:        Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PostTool, NativeEvent: "postToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"additional_context":"a"}`,
			enforced:  true,
			delivered: true,
		},
		{
			// No permission key and no reason: neither has a channel here.
			name:      "cursor session_start deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"additional_context":"a"}`,
			delivered: true,
		},
		{
			name:      "cursor post_tool deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PostTool, NativeEvent: "postToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"additional_context":"a"}`,
			delivered: true,
		},
		{
			name: "cursor session_start allow, no advice prints nothing, unenforced",
			in:   Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Allow},
		},
		{
			name: "cursor post_tool allow, no advice prints nothing, unenforced",
			in:   Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PostTool, NativeEvent: "postToolUse", Verdict: Allow},
		},
		{
			name:     "cursor session_start abstain, no advice",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Abstain},
			enforced: true,
		},
		{
			name:     "cursor post_tool abstain, no advice",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PostTool, NativeEvent: "postToolUse", Verdict: Abstain},
			enforced: true,
		},
		{
			// Cursor drops whitespace-only context, so it is printed but not
			// claimed as delivered.
			name:     "cursor session_start whitespace-only advice is printed but not delivered",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Abstain, Advice: "   "},
			stdout:   `{"additional_context":"   "}`,
			enforced: true,
		},
		{
			name:     "cursor post_tool whitespace-only advice is printed but not delivered",
			in:       Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PostTool, NativeEvent: "postToolUse", Verdict: Abstain, Advice: "   "},
			stdout:   `{"additional_context":"   "}`,
			enforced: true,
		},
		{
			name:     "agy post_tool abstain, no advice",
			in:       Input{Engine: vocab.Agy, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain},
			enforced: true,
		},
		{
			name: "agy post_tool deny with reason only drops the reason silently",
			in:   Input{Engine: vocab.Agy, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Deny, Reason: "r"},
		},
		{
			name:      "agy post_tool abstain with advice",
			in:        Input{Engine: vocab.Agy, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Abstain, Advice: "a"},
			stdout:    `{"overwriteResult":"a"}`,
			enforced:  true,
			delivered: true,
		},
		{
			name:      "agy post_tool deny with advice renders advice only, unenforced",
			in:        Input{Engine: vocab.Agy, CanonicalEvent: vocab.PostTool, NativeEvent: "PostToolUse", Verdict: Deny, Reason: "r", Advice: "a"},
			stdout:    `{"overwriteResult":"a"}`,
			delivered: true,
		},
	}

	for _, c := range cases {
		checkRendered(t, c.name, Render(c.in), c.stdout, c.enforced, c.delivered)
	}
}

// TestRenderCursorAdvisoryCap pins the additional_context cap. It counts UTF-16
// units, not bytes or runes, because that is how cursor-agent measures the
// string, and the advice is measured after trimming.
func TestRenderCursorAdvisoryCap(t *testing.T) {
	cases := []struct {
		name      string
		advice    string
		delivered bool
	}{
		{"ascii at the cap", strings.Repeat("a", 10000), true},
		{"ascii over the cap", strings.Repeat("a", 10001), false},
		{"astral at the cap, two units per rune", strings.Repeat("\U0001F600", 5000), true},
		{"astral over the cap", strings.Repeat("\U0001F600", 5001), false},
		{"two-byte runes at the cap, one unit per rune", strings.Repeat("é", 4000) + strings.Repeat("a", 6000), true},
		{"two-byte runes over the cap", strings.Repeat("é", 4000) + strings.Repeat("a", 6001), false},
		{"measured after trim", " " + strings.Repeat("a", 10000) + "\n", true},
		{"BOM alone trims to empty, as JS trim does", "\uFEFF", false},
		{"NEL is not trimmed by JS, so it counts toward the cap", strings.Repeat("a", 10000) + "\u0085", false},
		{"BOM is trimmed by JS", "\uFEFF" + strings.Repeat("a", 10000), true},
	}

	for _, c := range cases {
		in := Input{Engine: vocab.Cursor, CanonicalEvent: vocab.SessionStart, NativeEvent: "sessionStart", Verdict: Abstain, Advice: c.advice}
		got := Render(in)
		if got.Stdout == nil {
			t.Errorf("%s: stdout is nil, want the advice printed whether or not it is deliverable", c.name)
		}
		if got.AdviceDelivered != c.delivered {
			t.Errorf("%s: advice delivered = %v, want %v", c.name, got.AdviceDelivered, c.delivered)
		}
	}
}

// TestRenderPiAdvisoryOnlyEvents walks the whole (verdict × advice) matrix on
// Pi's two advisory-only events. The reply must stay a bare advisory whatever
// the verdict was: no block key — which is what piResponse.Block's omitempty
// buys — and no reason, since neither event has anywhere to act on one.
func TestRenderPiAdvisoryOnlyEvents(t *testing.T) {
	for _, event := range []string{vocab.SessionStart, vocab.PostTool} {
		native, ok := vocab.NativeEvent(vocab.Pi, event)
		if !ok {
			t.Fatalf("pi has no native %s event", event)
		}
		for _, v := range lattice {
			for _, advice := range []string{"", "a"} {
				in := Input{Engine: vocab.Pi, CanonicalEvent: event, NativeEvent: native, Verdict: v, Reason: "r", Advice: advice}
				want := ""
				if advice != "" {
					want = `{"advisory":"a"}`
				}
				// Enforced tracks abstain alone: delivering an advisory is not
				// acting on a verdict, and there is no decision slot here.
				name := fmt.Sprintf("pi %s %s advice=%q", event, v, advice)
				checkRendered(t, name, Render(in), want, v == Abstain, advice != "")
			}
		}
	}
}

// TestRenderPiPreToolNeverMixesBlockAndAdvisory walks the whole (verdict ×
// advice) matrix on Pi's pre_tool decision slot and decodes the reply as a
// bare key set: "block" appears iff the verdict denies the call (deny, or ask
// degraded to deny), "advisory" appears iff there's advice and the call was
// not blocked, and the two never appear together — a block's advice rides the
// reason field instead (renderPiDeny), never its own key.
func TestRenderPiPreToolNeverMixesBlockAndAdvisory(t *testing.T) {
	for _, v := range lattice {
		for _, advice := range []string{"", "a"} {
			in := Input{Engine: vocab.Pi, CanonicalEvent: vocab.PreTool, NativeEvent: "tool_call", Verdict: v, Reason: "r", Advice: advice}
			got := Render(in)

			keys := map[string]json.RawMessage{}
			if len(got.Stdout) > 0 {
				if err := json.Unmarshal(got.Stdout, &keys); err != nil {
					t.Fatalf("verdict=%s advice=%q: stdout not valid JSON: %s", v, advice, got.Stdout)
				}
			}

			_, hasBlock := keys["block"]
			wantBlock := v == Deny || v == Ask
			if hasBlock != wantBlock {
				t.Errorf("verdict=%s advice=%q: block key = %v, want %v", v, advice, hasBlock, wantBlock)
			}

			_, hasAdvisory := keys["advisory"]
			wantAdvisory := advice != "" && (v == Abstain || v == Allow)
			if hasAdvisory != wantAdvisory {
				t.Errorf("verdict=%s advice=%q: advisory key = %v, want %v", v, advice, hasAdvisory, wantAdvisory)
			}

			if hasBlock && hasAdvisory {
				t.Errorf("verdict=%s advice=%q: stdout has both block and advisory keys: %s", v, advice, got.Stdout)
			}
		}
	}
}

// TestRenderPiTurnEnd walks pi's settle-boundary decision slot (D3): deny
// renders the same block shape as pre_tool — falling back to
// turnEndEmptyDenyReason when a handler gives neither reason nor advice,
// rather than printing a bare block the bridge's own decision() would then
// caption "Blocked by hookyard" — ask/allow print nothing and stay unenforced
// (no degrade-to-deny, unlike pre_tool — there is no safe direction to force
// a continuation toward), abstain is enforced with no output, and a
// standalone advisory is never rendered even when the handler gave one.
// StopHookActive short-circuits every verdict to "print nothing", with
// Enforced tracking abstain alone.
func TestRenderPiTurnEnd(t *testing.T) {
	native, ok := vocab.NativeEvent(vocab.Pi, vocab.TurnEnd)
	if !ok {
		t.Fatal("pi has no native turn_end event")
	}
	cases := []struct {
		name      string
		verdict   Verdict
		reason    string
		advice    string
		stopHook  bool
		stdout    string
		enforced  bool
		delivered bool
	}{
		{name: "deny", verdict: Deny, reason: "r", stdout: `{"block":true,"reason":"r"}`, enforced: true},
		{
			name: "deny with advice joins reason and advice", verdict: Deny, reason: "r", advice: "adv",
			stdout: `{"block":true,"reason":"r\n\nadv"}`, enforced: true, delivered: true,
		},
		{
			name:    "deny with no reason and no advice falls back to the fixed continuation reason",
			verdict: Deny, reason: "", advice: "",
			stdout: `{"block":true,"reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
		},
		{
			name:    "deny with whitespace-only reason and no advice falls back to the fixed continuation reason",
			verdict: Deny, reason: "  ", advice: "",
			stdout: `{"block":true,"reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
		},
		{
			name: "deny with whitespace-only reason and advice uses advice alone", verdict: Deny, reason: " ", advice: "adv",
			stdout: `{"block":true,"reason":"adv"}`, enforced: true, delivered: true,
		},
		{name: "ask prints nothing, unenforced", verdict: Ask, reason: "r"},
		{name: "allow prints nothing, unenforced", verdict: Allow, reason: "r"},
		{name: "abstain prints nothing, enforced", verdict: Abstain, reason: "r", enforced: true},
		{
			name:    "abstain with advice still delivers nothing: turn_end has no advisory slot",
			verdict: Abstain, reason: "r", advice: "adv", enforced: true,
		},
		{name: "deny + stop_hook_active prints nothing, unenforced", verdict: Deny, reason: "r", stopHook: true},
		{name: "abstain + stop_hook_active stays enforced", verdict: Abstain, reason: "r", stopHook: true, enforced: true},
	}
	for _, c := range cases {
		in := Input{
			Engine: vocab.Pi, CanonicalEvent: vocab.TurnEnd, NativeEvent: native,
			Verdict: c.verdict, Reason: c.reason, Advice: c.advice, StopHookActive: c.stopHook,
		}
		checkRendered(t, "pi turn_end "+c.name, Render(in), c.stdout, c.enforced, c.delivered)
	}
}

// TestRenderStopTurnEnd walks Claude Code's and Codex's Stop decision slot
// (§11.3): deny renders the top-level {"decision":"block","reason":...}
// shape via renderStopBlock rather than hookSpecificOutput, falling back to
// turnEndEmptyDenyReason when a handler gives neither reason nor advice —
// ask/allow print nothing and stay unenforced (no degrade-to-deny, same as
// pi's turn_end), abstain is enforced with no output, and a standalone
// advisory is never rendered. StopHookActive short-circuits every verdict to
// "print nothing", with Enforced tracking abstain alone — the same shape as
// TestRenderPiTurnEnd, engine-general via renderTurnEnd.
func TestRenderStopTurnEnd(t *testing.T) {
	for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Codex} {
		native, ok := vocab.NativeEvent(engine, vocab.TurnEnd)
		if !ok {
			t.Fatalf("%s has no native turn_end event", engine)
		}
		cases := []struct {
			name      string
			verdict   Verdict
			reason    string
			advice    string
			stopHook  bool
			stdout    string
			enforced  bool
			delivered bool
		}{
			{name: "deny", verdict: Deny, reason: "r", stdout: `{"decision":"block","reason":"r"}`, enforced: true},
			{
				name: "deny with advice joins reason and advice", verdict: Deny, reason: "r", advice: "adv",
				stdout: `{"decision":"block","reason":"r\n\nadv"}`, enforced: true, delivered: true,
			},
			{
				name:    "deny with no reason and no advice falls back to the fixed continuation reason",
				verdict: Deny, reason: "", advice: "",
				stdout: `{"decision":"block","reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
			},
			{
				name: "deny with empty reason and advice uses advice alone, no stand-in", verdict: Deny, reason: "", advice: "adv",
				stdout: `{"decision":"block","reason":"adv"}`, enforced: true, delivered: true,
			},
			{
				name:    "deny with whitespace-only reason and no advice falls back to the fixed continuation reason",
				verdict: Deny, reason: "  ", advice: "",
				stdout: `{"decision":"block","reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
			},
			{
				name: "deny with whitespace-only reason and advice uses advice alone", verdict: Deny, reason: " ", advice: "adv",
				stdout: `{"decision":"block","reason":"adv"}`, enforced: true, delivered: true,
			},
			{name: "ask prints nothing, unenforced", verdict: Ask, reason: "r"},
			{name: "allow prints nothing, unenforced", verdict: Allow, reason: "r"},
			{name: "abstain prints nothing, enforced", verdict: Abstain, reason: "r", enforced: true},
			{
				name:    "abstain with advice still delivers nothing: turn_end has no advisory slot",
				verdict: Abstain, reason: "r", advice: "adv", enforced: true,
			},
			{name: "deny + stop_hook_active prints nothing, unenforced", verdict: Deny, reason: "r", stopHook: true},
			{name: "abstain + stop_hook_active stays enforced", verdict: Abstain, reason: "r", stopHook: true, enforced: true},
		}
		for _, c := range cases {
			in := Input{
				Engine: engine, CanonicalEvent: vocab.TurnEnd, NativeEvent: native,
				Verdict: c.verdict, Reason: c.reason, Advice: c.advice, StopHookActive: c.stopHook,
			}
			checkRendered(t, string(engine)+" turn_end "+c.name, Render(in), c.stdout, c.enforced, c.delivered)
		}
	}
}

// TestRenderAgyPreToolPrintsNothing pins the unenforced branch. The
// agy-PreToolUse.json notes record three probes: empty stdout left the tool
// running, non-JSON stdout blocked it, and a killed hook blocked it. A
// channel that blocks on non-JSON or on a killed hook is not an active
// guard. Nothing is printed for deny, ask, allow, or abstain — in particular
// not {"decision":"deny"}, {"decision":"ask"}, or "allow" — and Enforced is
// false for all four, advice included.
func TestRenderAgyPreToolPrintsNothing(t *testing.T) {
	for _, v := range lattice {
		for _, advice := range []string{"", "a"} {
			in := Input{
				Engine: vocab.Agy, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse",
				Verdict: v, Reason: "r", Advice: advice,
			}
			name := fmt.Sprintf("agy pre_tool %s advice=%q", v, advice)
			checkRendered(t, name, Render(in), "", false, false)
		}
	}
}

// TestRenderAgyTurnEnd walks agy's Stop decision slot. Deny renders
// {"decision":"continue","reason":...} through renderTurnEnd. Ask and allow
// print nothing and stay unenforced. Abstain prints nothing and is enforced.
// StopHookActive (continuationActive true) suppresses the block. A missing
// or false continuationActive leaves StopHookActive false, so the deny case
// below still prints.
func TestRenderAgyTurnEnd(t *testing.T) {
	native, ok := vocab.NativeEvent(vocab.Agy, vocab.TurnEnd)
	if !ok {
		t.Fatal("agy has no native turn_end event")
	}
	cases := []struct {
		name      string
		verdict   Verdict
		reason    string
		advice    string
		stopHook  bool
		stdout    string
		enforced  bool
		delivered bool
	}{
		{name: "deny", verdict: Deny, reason: "r", stdout: `{"decision":"continue","reason":"r"}`, enforced: true},
		{
			name: "deny with advice joins reason and advice", verdict: Deny, reason: "r", advice: "adv",
			stdout: `{"decision":"continue","reason":"r\n\nadv"}`, enforced: true, delivered: true,
		},
		{
			name:    "deny with no reason and no advice falls back to the fixed continuation reason",
			verdict: Deny, reason: "", advice: "",
			stdout: `{"decision":"continue","reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
		},
		{
			name: "deny with empty reason and advice uses advice alone", verdict: Deny, reason: "", advice: "adv",
			stdout: `{"decision":"continue","reason":"adv"}`, enforced: true, delivered: true,
		},
		{name: "ask prints nothing, unenforced", verdict: Ask, reason: "r"},
		{name: "allow prints nothing, unenforced", verdict: Allow, reason: "r"},
		{name: "abstain prints nothing, enforced", verdict: Abstain, reason: "r", enforced: true},
		{
			name:    "abstain with advice still delivers nothing: turn_end has no advisory slot",
			verdict: Abstain, reason: "r", advice: "adv", enforced: true,
		},
		{name: "deny + continuationActive prints nothing, unenforced", verdict: Deny, reason: "r", stopHook: true},
		{name: "abstain + continuationActive stays enforced", verdict: Abstain, reason: "r", stopHook: true, enforced: true},
	}
	for _, c := range cases {
		in := Input{
			Engine: vocab.Agy, CanonicalEvent: vocab.TurnEnd, NativeEvent: native,
			Verdict: c.verdict, Reason: c.reason, Advice: c.advice, StopHookActive: c.stopHook,
		}
		checkRendered(t, "agy turn_end "+c.name, Render(in), c.stdout, c.enforced, c.delivered)
	}
}

// TestRenderGrokPreTool pins Grok-native PreToolUse (native "PreToolUse").
// deny and ask use decision/reason. Explicit allow prints nothing and is
// unenforced. Legacy preToolUse stays permission/user_message
// (TestRenderOnDecisionCapableEvents).
func TestRenderGrokPreTool(t *testing.T) {
	cases := []struct {
		name      string
		verdict   Verdict
		reason    string
		advice    string
		stdout    string
		enforced  bool
		delivered bool
	}{
		{name: "deny", verdict: Deny, reason: "r", stdout: `{"decision":"deny","reason":"r"}`, enforced: true},
		{
			name: "deny joins reason and advice", verdict: Deny, reason: "r", advice: "a",
			stdout: `{"decision":"deny","reason":"r\n\na"}`, enforced: true, delivered: true,
		},
		{name: "deny with neither reason nor advice", verdict: Deny, stdout: `{"decision":"deny"}`, enforced: true},
		{name: "ask", verdict: Ask, reason: "r", stdout: `{"decision":"ask","reason":"r"}`, enforced: true},
		{name: "ask with no reason", verdict: Ask, stdout: `{"decision":"ask"}`, enforced: true},
		{name: "allow prints nothing, unenforced", verdict: Allow, reason: "r", advice: "a"},
		{name: "abstain prints nothing, enforced", verdict: Abstain, enforced: true},
		{name: "abstain with advice is not delivered", verdict: Abstain, advice: "a", enforced: true},
	}
	for _, c := range cases {
		in := Input{
			Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse",
			Verdict: c.verdict, Reason: c.reason, Advice: c.advice,
		}
		checkRendered(t, "grok PreToolUse "+c.name, Render(in), c.stdout, c.enforced, c.delivered)
	}
}

// TestRenderGrokStop walks Grok's native Stop through renderTurnEnd and
// renderStopBlock: deny is {"decision":"block","reason":...}.
func TestRenderGrokStop(t *testing.T) {
	cases := []struct {
		name      string
		verdict   Verdict
		reason    string
		advice    string
		stopHook  bool
		stdout    string
		enforced  bool
		delivered bool
	}{
		{name: "deny", verdict: Deny, reason: "r", stdout: `{"decision":"block","reason":"r"}`, enforced: true},
		{
			name: "deny with advice joins reason and advice", verdict: Deny, reason: "r", advice: "adv",
			stdout: `{"decision":"block","reason":"r\n\nadv"}`, enforced: true, delivered: true,
		},
		{
			name:    "deny with no reason and no advice falls back to the fixed continuation reason",
			verdict: Deny,
			stdout:  `{"decision":"block","reason":"` + turnEndEmptyDenyReason + `"}`, enforced: true,
		},
		{name: "ask prints nothing, unenforced", verdict: Ask, reason: "r"},
		{name: "allow prints nothing, unenforced", verdict: Allow, reason: "r"},
		{name: "abstain prints nothing, enforced", verdict: Abstain, enforced: true},
		{name: "deny + stopHookActive prints nothing, unenforced", verdict: Deny, reason: "r", stopHook: true},
	}
	for _, c := range cases {
		in := Input{
			Engine: vocab.Cursor, CanonicalEvent: vocab.TurnEnd, NativeEvent: "Stop",
			Verdict: c.verdict, Reason: c.reason, Advice: c.advice, StopHookActive: c.stopHook,
		}
		checkRendered(t, "grok Stop "+c.name, Render(in), c.stdout, c.enforced, c.delivered)
	}
}

// TestRenderCursorLegacyStopPrintsNothing pins native "stop": a lowercase
// stop is not Grok's Stop decision slot, so a deny prints nothing.
func TestRenderCursorLegacyStopPrintsNothing(t *testing.T) {
	native, ok := vocab.NativeEvent(vocab.Cursor, vocab.TurnEnd)
	if !ok || native != "stop" {
		t.Fatalf("cursor turn_end native = %q, %v; want stop", native, ok)
	}
	for _, v := range lattice {
		in := Input{
			Engine: vocab.Cursor, CanonicalEvent: vocab.TurnEnd, NativeEvent: native,
			Verdict: v, Reason: "r", Advice: "a",
		}
		checkRendered(t, "cursor stop "+string(v), Render(in), "", v == Abstain, false)
	}
}

func TestRenderDoesNotRenderPermissionRequest(t *testing.T) {
	// A confirmed decision channel hookyard deliberately leaves unrendered
	// (§4): a computed deny arrives here unenforced, and says so.
	for _, v := range lattice {
		in := Input{Engine: vocab.ClaudeCode, NativeEvent: "PermissionRequest", Verdict: v, Reason: "r", Advice: "a"}
		checkRendered(t, "claude-code:PermissionRequest "+string(v), Render(in), "", v == Abstain, false)
	}
}

// TestHasDecisionSlotTurnEnd pins §11.3/D3: pi, Claude Code, Codex, and agy
// all get a decision slot on their native turn_end. Cursor's native "stop"
// does not; Grok's native "Stop" does. pi's pre_tool slot is unaffected by
// the split of Pi out of the shared Claude/Codex case in HasDecisionSlot.
func TestHasDecisionSlotTurnEnd(t *testing.T) {
	if !HasDecisionSlot(vocab.Pi, vocab.TurnEnd, "agent_before_settle") {
		t.Error("HasDecisionSlot(Pi, TurnEnd, agent_before_settle) = false, want true")
	}
	if !HasDecisionSlot(vocab.Pi, vocab.PreTool, "tool_call") {
		t.Error("HasDecisionSlot(Pi, PreTool, tool_call) = false, want true")
	}
	for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Codex} {
		native, ok := vocab.NativeEvent(engine, vocab.TurnEnd)
		if !ok {
			t.Fatalf("%s has no native turn_end event", engine)
		}
		if !HasDecisionSlot(engine, vocab.TurnEnd, native) {
			t.Errorf("HasDecisionSlot(%s, TurnEnd, %s) = false, want true", engine, native)
		}
	}
	native, ok := vocab.NativeEvent(vocab.Cursor, vocab.TurnEnd)
	if !ok {
		t.Fatal("cursor has no native turn_end event")
	}
	if HasDecisionSlot(vocab.Cursor, vocab.TurnEnd, native) {
		t.Errorf("HasDecisionSlot(Cursor, TurnEnd, %s) = true, want false", native)
	}
	if !HasDecisionSlot(vocab.Cursor, vocab.TurnEnd, "Stop") {
		t.Error(`HasDecisionSlot(Cursor, TurnEnd, "Stop") = false, want true`)
	}
	if !HasDecisionSlot(vocab.Agy, vocab.TurnEnd, "Stop") {
		t.Error("HasDecisionSlot(Agy, TurnEnd, Stop) = false, want true")
	}
	if !HasDecisionSlot(vocab.Agy, vocab.PreTool, "PreToolUse") {
		t.Error("HasDecisionSlot(Agy, PreTool, PreToolUse) = false, want true")
	}
}

// TestHasAdvisorySlotTurnEnd pins that turn_end's decision slot has no
// matching advisory slot on any engine: a standalone advisory is never
// delivered there.
func TestHasAdvisorySlotTurnEnd(t *testing.T) {
	for _, engine := range vocab.Engines {
		native, ok := vocab.NativeEvent(engine, vocab.TurnEnd)
		if !ok {
			t.Fatalf("%s has no native turn_end event", engine)
		}
		if HasAdvisorySlot(engine, vocab.TurnEnd, native) {
			t.Errorf("HasAdvisorySlot(%s, TurnEnd, %s) = true, want false", engine, native)
		}
	}
	if HasAdvisorySlot(vocab.Cursor, vocab.TurnEnd, "Stop") {
		t.Error(`HasAdvisorySlot(Cursor, TurnEnd, "Stop") = true, want false`)
	}
}

// TestHasGuardSlot pins the predicate validateLane uses (D3, §11.3): it
// agrees with HasDecisionSlot everywhere except turn_end, which requests a
// continuation and guards no call.
func TestHasGuardSlot(t *testing.T) {
	if !HasGuardSlot(vocab.Pi, vocab.PreTool, "tool_call") {
		t.Error("HasGuardSlot(Pi, PreTool, tool_call) = false, want true")
	}
	if HasGuardSlot(vocab.Pi, vocab.TurnEnd, "agent_before_settle") {
		t.Error("HasGuardSlot(Pi, TurnEnd, agent_before_settle) = true, want false")
	}
	if !HasGuardSlot(vocab.Cursor, "", "beforeShellExecution") {
		t.Error("HasGuardSlot(Cursor, beforeShellExecution) = false, want true")
	}
	if !HasGuardSlot(vocab.ClaudeCode, vocab.PreTool, "PreToolUse") {
		t.Error("HasGuardSlot(ClaudeCode, PreTool, PreToolUse) = false, want true")
	}
	for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Codex, vocab.Agy} {
		native, ok := vocab.NativeEvent(engine, vocab.TurnEnd)
		if !ok {
			t.Fatalf("%s has no native turn_end event", engine)
		}
		if HasGuardSlot(engine, vocab.TurnEnd, native) {
			t.Errorf("HasGuardSlot(%s, TurnEnd, %s) = true, want false", engine, native)
		}
	}
	if !HasGuardSlot(vocab.Agy, vocab.PreTool, "PreToolUse") {
		t.Error("HasGuardSlot(Agy, PreTool, PreToolUse) = false, want true")
	}
	if HasGuardSlot(vocab.Cursor, vocab.TurnEnd, "Stop") {
		t.Error(`HasGuardSlot(Cursor, TurnEnd, "Stop") = true, want false`)
	}
	if HasGuardSlot(vocab.Cursor, vocab.TurnEnd, "stop") {
		t.Error(`HasGuardSlot(Cursor, TurnEnd, "stop") = true, want false`)
	}
}

func TestCapabilityTable(t *testing.T) {
	for _, engine := range vocab.Engines {
		for _, event := range vocab.CanonicalEvents {
			native, ok := vocab.NativeEvent(engine, event)
			if !ok {
				// agy has no prompt_submit or pre_compact.
				continue
			}
			want := event == vocab.PreTool
			// Pi, Claude Code, Codex, and agy also have a decision slot on
			// turn_end: a consolidated deny there asks the engine to continue
			// instead of stopping. Cursor's native event here is "stop", which
			// stays false. Grok's "Stop" is asserted after the loop.
			if event == vocab.TurnEnd && engine != vocab.Cursor {
				want = true
			}
			if got := HasDecisionSlot(engine, event, native); got != want {
				t.Errorf("HasDecisionSlot(%s, %s) = %v, want %v", engine, event, got, want)
			}
			wantAdvisory := want && engine != vocab.Codex
			// Claude Code and Pi both reach the model off the permission path.
			if engine == vocab.ClaudeCode || engine == vocab.Pi {
				wantAdvisory = event == vocab.PreTool || event == vocab.SessionStart || event == vocab.PostTool
			}
			// Codex delivers additionalContext on all five events the
			// 0.156.1 probe confirmed: SessionStart, UserPromptSubmit,
			// PreToolUse and PostToolUse here, SubagentStart via the scoped
			// map asserted below.
			if engine == vocab.Codex {
				wantAdvisory = event == vocab.SessionStart || event == vocab.PromptSubmit ||
					event == vocab.PreTool || event == vocab.PostTool
			}
			// Cursor's decision events plus the standalone additional_context
			// slots on sessionStart and postToolUse.
			if engine == vocab.Cursor {
				wantAdvisory = event == vocab.PreTool || event == vocab.SessionStart || event == vocab.PostTool
			}
			// agy: decision on pre_tool and turn_end only; advisory on
			// pre_tool and post_tool. turn_end's decision does not carry an
			// advisory slot.
			if engine == vocab.Agy {
				wantAdvisory = event == vocab.PreTool || event == vocab.PostTool
			}
			if got := HasAdvisorySlot(engine, event, native); got != wantAdvisory {
				t.Errorf("HasAdvisorySlot(%s, %s) = %v, want %v", engine, event, got, wantAdvisory)
			}
		}
	}

	for native := range cursorScopedDecisionEvents {
		if !HasDecisionSlot(vocab.Cursor, "", native) {
			t.Errorf("HasDecisionSlot(cursor, %s) = false, want true", native)
		}
		if !HasAdvisorySlot(vocab.Cursor, "", native) {
			t.Errorf("HasAdvisorySlot(cursor, %s) = false, want true", native)
		}
		// The scoped names are Cursor's alone.
		for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Codex, vocab.Agy} {
			if HasDecisionSlot(engine, "", native) {
				t.Errorf("HasDecisionSlot(%s, %s) = true, want false", engine, native)
			}
		}
	}

	for native := range codexScopedAdvisoryEvents {
		if !HasAdvisorySlot(vocab.Codex, "", native) {
			t.Errorf("HasAdvisorySlot(codex, %s) = false, want true", native)
		}
		// SubagentStart is advisory-only on Codex, and the scoped name is
		// Codex's alone.
		if HasDecisionSlot(vocab.Codex, "", native) {
			t.Errorf("HasDecisionSlot(codex, %s) = true, want false", native)
		}
		for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Pi, vocab.Cursor, vocab.Agy} {
			if HasAdvisorySlot(engine, "", native) {
				t.Errorf("HasAdvisorySlot(%s, %s) = true, want false", engine, native)
			}
		}
	}

	if HasDecisionSlot(vocab.Cursor, vocab.TurnEnd, "stop") {
		t.Error(`HasDecisionSlot(Cursor, TurnEnd, "stop") = true, want false`)
	}
	if !HasDecisionSlot(vocab.Cursor, vocab.TurnEnd, "Stop") {
		t.Error(`HasDecisionSlot(Cursor, TurnEnd, "Stop") = false, want true`)
	}
	if HasAdvisorySlot(vocab.Cursor, vocab.TurnEnd, "Stop") {
		t.Error(`HasAdvisorySlot(Cursor, TurnEnd, "Stop") = true, want false`)
	}
}

const captureScript = "../../docs/design/fixtures/hook-payloads/capture-hook.sh"

var singleQuotedJSON = regexp.MustCompile(`'(\{.*\})'`)

// capturedResponses pulls the deny responses capture-hook.sh sends out of the
// committed script itself: these three engines each blocked a live tool call on
// exactly these bytes, so retyping them here would assert against a copy rather
// than against the ground truth.
func capturedResponses(t *testing.T, marker string) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(captureScript)
	if err != nil {
		t.Fatal(err)
	}
	var found [][]byte
	for line := range strings.SplitSeq(string(raw), "\n") {
		if !strings.Contains(line, marker) {
			continue
		}
		quoted := singleQuotedJSON.FindStringSubmatch(line)
		if quoted == nil {
			continue
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(quoted[1])); err != nil {
			t.Fatalf("%s: %q is not JSON: %v", captureScript, quoted[1], err)
		}
		found = append(found, compact.Bytes())
	}
	if len(found) == 0 {
		t.Fatalf("no %s deny response found in %s: this assertion has silently become a no-op, "+
			"so re-point it at the script's current deny responses rather than deleting it", marker, captureScript)
	}
	return found
}

func TestDenyRenderingsMatchTheCapturedResponses(t *testing.T) {
	const reason = "hookyard probe deny"

	for _, want := range capturedResponses(t, `"hookSpecificOutput":`) {
		for _, engine := range []vocab.Engine{vocab.ClaudeCode, vocab.Codex} {
			in := Input{Engine: engine, CanonicalEvent: vocab.PreTool, NativeEvent: "PreToolUse", Verdict: Deny, Reason: reason}
			if got := Render(in).Stdout; !bytes.Equal(got, want) {
				t.Errorf("%s deny rendering = %s, want %s", engine, got, want)
			}
		}
	}

	for _, want := range capturedResponses(t, `"permission":`) {
		in := Input{Engine: vocab.Cursor, CanonicalEvent: vocab.PreTool, NativeEvent: "preToolUse", Verdict: Deny, Reason: reason}
		if got := Render(in).Stdout; !bytes.Equal(got, want) {
			t.Errorf("cursor deny rendering = %s, want %s", got, want)
		}
	}
}

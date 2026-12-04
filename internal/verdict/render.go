package verdict

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/noamsto/hookyard/internal/vocab"
)

// Input is one consolidated decision, addressed to one engine on one event.
// The native event is carried alongside the canonical one because it is what
// the response echoes back as hookEventName.
type Input struct {
	Engine         vocab.Engine
	CanonicalEvent string
	NativeEvent    string
	Verdict        Verdict
	Reason         string
	Advice         string
	// StopHookActive is set for turn_end on pi, Claude Code, Codex, agy, and
	// Grok's native Stop. pi, Claude Code, and Codex read stop_hook_active.
	// agy reads continuationActive: missing or false leaves this false, so
	// the first deny still prints. Grok's native Stop (cursor engine,
	// canonical turn_end, native event exactly "Stop") reads stopHookActive.
	// JSON true and false return themselves. A missing, null, or non-bool
	// value is true, so an unreadable flag settles instead of forcing another
	// continuation. Lowercase native "stop" and stop_hook_active are not that
	// read. True means a block rendered now would not be acted on: on pi (D3,
	// docs/design/hookyard.md §11.2) the bridge already spent this run's one
	// continuation; on Claude Code, Codex, and Grok (§11.3) this Stop is
	// already a continuation a Stop hook forced. On agy, continuationActive
	// true is that same "already continuing" signal.
	// Render must not print a block it knows the engine will ignore — doing
	// so would leave the record claiming an enforcement that never happened.
	StopHookActive bool
}

// Rendered is what the router prints and what it records. Enforced is false
// exactly when a verdict was computed that the engine cannot act on — an
// allow rendered to Codex, or any verdict on an event whose engine has no
// decision slot — which is the distinction the record would otherwise lie
// about.
type Rendered struct {
	Stdout          []byte
	Enforced        bool
	AdviceDelivered bool
}

// codexEmptyDenyReason stands in for an absent reason on Codex, which rejects
// a deny that carries none — and a rejected deny is an allowed tool call.
const codexEmptyDenyReason = "denied by hookyard handler"

// turnEndEmptyDenyReason stands in for a turn_end deny with a blank reason
// and no advice. Without it, Codex's stop parser trims the reason and
// rejects a block whose reason is blank (whitespace-only counts) — so the
// deny would not block at all — and on pi, renderPiDeny would print bare
// "{"block":true}", leaving the bridge's own decision() to fall back to
// "Blocked by hookyard" for the continuation message, the opposite of what a
// handler that denies a settle is trying to say (keep going, don't stop).
const turnEndEmptyDenyReason = "a hookyard handler asked you to keep working before finishing"

// hookSpecificOutput is the wrapper Claude Code and Codex share. Codex gets
// the same nested shape rather than a top-level decision because capture-hook.sh
// sent both engines this byte-identical response and Codex blocked the call;
// rendering the deny top-level instead would be an unenforced deny on the
// engine with the narrowest channel.
type hookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	AdditionalContext        string `json:"additionalContext,omitempty"`
}

type hookResponse struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

type cursorResponse struct {
	Permission  string `json:"permission"`
	UserMessage string `json:"user_message,omitempty"`
}

// cursorAdvisory is Cursor's standalone advisory shape on sessionStart and postToolUse.
type cursorAdvisory struct {
	AdditionalContext string `json:"additional_context"`
}

// cursorAdditionalContextMax is cursor-agent's hooks-carriers cap on
// additional_context (2026.10.01 bundle; docs/design/fixtures/cursor-advisory/).
// The carrier trims the value, then measures JS string length — UTF-16 code
// units, not bytes or runes — and drops an over-cap value with a warning.
// cursorDeliverable trims the way JS does, so the measured length matches.
const cursorAdditionalContextMax = 10000

// piResponse is the bridge's wire shape on both of Pi's reply paths: a block
// with its reason, which the bridge answers by refusing the call (returning
// nothing is allow), or a standalone advisory it delivers as a message — on
// session_start and post_tool as an injected or appended message, and on
// pre_tool as text appended to that call's own tool result (§11.1). Block
// carries omitempty because the two paths are disjoint on the wire — an
// advisory reply spelling "block":false would read as a decision no handler
// made — and renderPiDeny, the only producer of a block, always sets it true.
type piResponse struct {
	Block    bool   `json:"block,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Advisory string `json:"advisory,omitempty"`
}

// stopResponse is Claude Code's and Codex's Stop block, top-level rather than
// nested inside hookSpecificOutput: permissionDecision is a PreToolUse
// contract (§4), and Stop's own contract on both engines puts decision/reason
// at the top of the object instead — confirmed for Codex by
// stop.command.output.schema.json (rust-v0.156.1), whose additionalProperties:false
// means no other key, hookSpecificOutput included, may ride along. No
// omitempty: renderStopBlock is the only producer and always sets both.
type stopResponse struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// agyContinueResponse is agy's Stop deny. decision "continue" asks the engine
// to keep going. No omitempty: renderAgyContinue is the only producer and
// always sets both.
type agyContinueResponse struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// agyOverwrite is agy's post_tool advisory. renderAgyAdvisoryOnly emits it
// only when advice is non-empty.
type agyOverwrite struct {
	OverwriteResult string `json:"overwriteResult"`
}

// grokDecision is Grok-native PreToolUse (native event "PreToolUse"). Legacy
// preToolUse stays on cursorResponse.
type grokDecision struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

// Render turns a consolidated decision into the bytes one engine expects on
// one event. It is total: an (engine, event) pair with no decision slot and no
// advisory slot prints nothing rather than failing, so no caller needs a
// fallback on this path. Stdout is nil whenever nothing is printed.
func Render(in Input) Rendered {
	hasDecision := HasDecisionSlot(in.Engine, in.CanonicalEvent, in.NativeEvent)
	if hasDecision {
		if in.CanonicalEvent == vocab.TurnEnd {
			switch in.Engine {
			case vocab.Pi:
				return renderTurnEnd(in, renderPiDeny)
			case vocab.ClaudeCode, vocab.Codex:
				return renderTurnEnd(in, renderStopBlock)
			case vocab.Cursor:
				// Native "Stop" is Grok's turn_end. Legacy "stop" is not a
				// decision slot, so it never reaches this branch.
				if in.NativeEvent == "Stop" {
					return renderTurnEnd(in, renderStopBlock)
				}
			case vocab.Agy:
				// continuationActive missing or false leaves StopHookActive
				// false, so the first deny still prints.
				return renderTurnEnd(in, renderAgyContinue)
			}
			return Rendered{Enforced: in.Verdict == Abstain}
		}
		switch in.Engine {
		case vocab.ClaudeCode:
			return renderClaudeCode(in)
		case vocab.Codex:
			return renderCodex(in)
		case vocab.Cursor:
			return renderCursor(in)
		case vocab.Pi:
			return renderPi(in)
		case vocab.Agy:
			return renderAgyPreTool(in)
		}
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	// This branch is an advisory slot with no decision slot. agy pre_tool has
	// both and returns above, printing nothing.
	if HasAdvisorySlot(in.Engine, in.CanonicalEvent, in.NativeEvent) {
		switch in.Engine {
		case vocab.ClaudeCode:
			return renderClaudeCodeAdvisoryOnly(in)
		case vocab.Codex:
			return renderCodexAdvisoryOnly(in)
		case vocab.Pi:
			return renderPiAdvisoryOnly(in)
		case vocab.Cursor:
			return renderCursorAdvisoryOnly(in)
		case vocab.Agy:
			return renderAgyAdvisoryOnly(in)
		}
	}
	return Rendered{Enforced: in.Verdict == Abstain}
}

// renderClaudeCode also carries standalone advice, in the additionalContext-only
// shape §7 confirms reaches the model today.
func renderClaudeCode(in Input) Rendered {
	if in.Verdict == Abstain && in.Advice == "" {
		return Rendered{Enforced: true}
	}
	out := hookSpecificOutput{HookEventName: in.NativeEvent, AdditionalContext: in.Advice}
	if in.Verdict != Abstain {
		out.PermissionDecision = string(in.Verdict)
		out.PermissionDecisionReason = in.Reason
	}
	return Rendered{Stdout: marshal(hookResponse{out}), Enforced: true, AdviceDelivered: in.Advice != ""}
}

// renderClaudeCodeAdvisoryOnly renders additionalContext on an event where
// Claude Code has an advisory slot but no decision slot (session_start,
// post_tool). There is nowhere to put permissionDecision on these events —
// rendering it would be inventing a channel that doesn't exist — so a
// non-Abstain verdict here is recorded unenforced, the same as any other
// verdict computed off a decision slot.
func renderClaudeCodeAdvisoryOnly(in Input) Rendered {
	if in.Advice == "" {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	out := hookSpecificOutput{HookEventName: in.NativeEvent, AdditionalContext: in.Advice}
	return Rendered{Stdout: marshal(hookResponse{out}), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
}

// renderCodexAdvisoryOnly renders additionalContext on the Codex events with
// an advisory slot but no decision slot: session_start, prompt_submit,
// post_tool, and the engine-scoped subagent_start. Those output schemas have no
// permissionDecision (and are deny_unknown_fields), so a non-Abstain verdict is
// recorded unenforced and only the advice is printed. pre_tool is not here: it
// has a decision slot too, so it renders through renderCodex.
func renderCodexAdvisoryOnly(in Input) Rendered {
	if in.Advice == "" {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	out := hookSpecificOutput{HookEventName: in.NativeEvent, AdditionalContext: in.Advice}
	return Rendered{Stdout: marshal(hookResponse{out}), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
}

// renderCodex renders the deny arm, plus ask degraded to deny per §7's rule
// for engines whose decision shape is binary, and carries advice on the
// advisory slot that pre_tool also has. A deny (and a degraded ask) carries the
// advice in additionalContext beside the permissionDecision — the full shape
// the 0.156.1 deny+advice probe confirmed Codex acts on while still delivering
// the advice. An abstain or allow with advice prints additionalContext alone,
// with no permissionDecision: Codex rejects an explicit allow by name, so the
// decision is not rendered and stays unenforced (Enforced true only for
// abstain), while the advice still rides the channel. Without advice, an allow
// prints nothing, leaving Codex's own permission flow to run, which is not what
// an allow asked for — on Claude Code the same verdict bypasses the prompt, and
// the record must not call both outcomes enforced.
func renderCodex(in Input) Rendered {
	switch in.Verdict {
	case Deny:
		reason := in.Reason
		if reason == "" {
			reason = codexEmptyDenyReason
		}
		return renderCodexDeny(in.NativeEvent, reason, in.Advice)
	case Ask:
		return renderCodexDeny(in.NativeEvent, codexAskDegradedReason(in.Reason), in.Advice)
	default:
		if in.Advice != "" {
			out := hookSpecificOutput{HookEventName: in.NativeEvent, AdditionalContext: in.Advice}
			return Rendered{Stdout: marshal(hookResponse{out}), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
		}
		return Rendered{Enforced: in.Verdict == Abstain}
	}
}

// codexAskDegradedReason is the permissionDecisionReason Codex sees for a
// degraded ask: Codex's decision channel has no ask arm (§4), so §7's
// binary-engine rule denies instead. A handler's own reason for asking rides
// along when it gave one.
func codexAskDegradedReason(handlerReason string) string {
	const degraded = "hookyard verdict was ask; Codex has no ask channel, so the call was denied"
	if handlerReason == "" {
		return degraded
	}
	return handlerReason + " — " + degraded
}

func renderCodexDeny(nativeEvent, reason, advice string) Rendered {
	out := hookSpecificOutput{
		HookEventName:            nativeEvent,
		PermissionDecision:       string(Deny),
		PermissionDecisionReason: reason,
		AdditionalContext:        advice,
	}
	return Rendered{Stdout: marshal(hookResponse{out}), Enforced: true, AdviceDelivered: advice != ""}
}

// renderCursor renders the decision-slot path. Standalone advice on a decision
// event (abstain+advice) is dropped: the one confirmed decision shape pairs
// user_message with a permission, i.e. as a deny reason, and recording delivery
// for a slot that may be ignored would convert a stated loss back into a silent
// one. Standalone advice on session_start and post_tool goes through
// renderCursorAdvisoryOnly instead.
func renderCursor(in Input) Rendered {
	if in.NativeEvent == "PreToolUse" {
		return renderGrokPreTool(in)
	}
	if in.Verdict == Abstain {
		return Rendered{Enforced: true}
	}
	// One text slot, so a reason and advice riding together are joined into it.
	var message []string
	if in.Reason != "" {
		message = append(message, in.Reason)
	}
	if in.Advice != "" {
		message = append(message, in.Advice)
	}
	out := cursorResponse{Permission: string(in.Verdict), UserMessage: strings.Join(message, "\n\n")}
	return Rendered{Stdout: marshal(out), Enforced: true, AdviceDelivered: in.Advice != ""}
}

// renderGrokPreTool renders Grok-native PreToolUse. deny and ask use
// decision/reason, with advice joined into the one reason field, and are
// enforced. Explicit allow prints nothing and stays unenforced: a printed
// allow would auto-approve, and silence leaves Grok's own permission flow,
// which is not the allow the handler asked for. Abstain prints nothing and
// is enforced. Legacy preToolUse never reaches here; it stays on
// permission/user_message in renderCursor.
func renderGrokPreTool(in Input) Rendered {
	switch in.Verdict {
	case Deny, Ask:
		out := grokDecision{Decision: string(in.Verdict), Reason: joinReasonAdvice(in.Reason, in.Advice)}
		return Rendered{Stdout: marshal(out), Enforced: true, AdviceDelivered: in.Advice != ""}
	case Allow:
		return Rendered{}
	default: // Abstain
		return Rendered{Enforced: true}
	}
}

// renderCursorAdvisoryOnly renders additional_context on the Cursor events with
// an advisory slot but no decision slot: session_start and post_tool. There is
// no permission to put beside it, so a non-Abstain verdict is recorded
// unenforced and only the advice is printed. The payload is printed even when
// cursorDeliverable says the engine will drop it: sessionStart on the CLI was
// not seen passing through the capped carrier path, so AdviceDelivered
// under-claims rather than over-claims.
func renderCursorAdvisoryOnly(in Input) Rendered {
	if in.Advice == "" {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	return Rendered{
		Stdout:          marshal(cursorAdvisory{in.Advice}),
		Enforced:        in.Verdict == Abstain,
		AdviceDelivered: cursorDeliverable(in.Advice),
	}
}

// cursorDeliverable reports whether Cursor keeps advice as additional_context:
// non-empty after trim and within cursorAdditionalContextMax UTF-16 units.
func cursorDeliverable(advice string) bool {
	t := strings.TrimFunc(advice, isJSTrimmed)
	units := 0
	for _, r := range t {
		// A Go string never yields a surrogate: invalid bytes decode to U+FFFD.
		units += utf16.RuneLen(r)
	}
	return t != "" && units <= cursorAdditionalContextMax
}

// isJSTrimmed reports whether String.prototype.trim strips r. ECMAScript trims
// WhiteSpace (U+FEFF and every Zs) and LineTerminators; unicode.IsSpace is that
// set minus U+FEFF, plus U+0085, which JS leaves alone.
func isJSTrimmed(r rune) bool {
	return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r))
}

// renderPi renders the deny arm, plus ask degraded to deny per §7's rule for
// binary-channel engines — Pi has no ask arm and no wire form for allow at
// all, so an explicit allow falls through to the default case below exactly
// as Codex's does. That case also carries standalone advice, if any, as an
// advisory, which the bridge appends to that call's own tool result. With no
// advice there is nothing to print, and Enforced stays false for an explicit
// allow: not blocking already is allow, so there is nothing this render step
// could add.
func renderPi(in Input) Rendered {
	switch in.Verdict {
	case Deny:
		return renderPiDeny(in.Reason, in.Advice)
	case Ask:
		return renderPiDeny(piAskDegradedReason(in.Reason), in.Advice)
	default:
		if in.Advice != "" {
			return Rendered{Stdout: marshal(piResponse{Advisory: in.Advice}), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
		}
		return Rendered{Enforced: in.Verdict == Abstain}
	}
}

// piAskDegradedReason is Pi's own text for a degraded ask. It must not reuse
// codexAskDegradedReason verbatim: the string names the engine that has no
// ask channel, and printing "Codex" into a Pi deny would mislead about which
// engine's response this is.
func piAskDegradedReason(handlerReason string) string {
	const degraded = "hookyard verdict was ask; Pi has no ask channel, so the call was denied"
	if handlerReason == "" {
		return degraded
	}
	return handlerReason + " — " + degraded
}

// renderTurnEnd renders the turn_end decision slot (pi D3, Claude Code and
// Codex §11.3, agy Stop, Grok native Stop). Deny means "do not stop yet —
// continue with this reason", rendered through the engine's own block wire
// shape (renderPiDeny for pi, renderStopBlock for Claude Code, Codex, and
// Grok's native Stop, renderAgyContinue for agy). Unlike pre_tool's
// renderPi/renderCodex, Ask is not degraded to deny, because there is no safe
// direction to degrade to here — a forced continuation is not "safer" than
// stopping. Allow and Abstain print nothing; Abstain alone is
// enforced, since it is the only verdict here that matches what the engine
// would have done anyway. A standalone (non-deny) advisory is never
// rendered: HasAdvisorySlot excludes TurnEnd on every engine — Claude Code's
// Stop has no additionalContext, and pi's turn_end has no advisory slot
// either.
//
// StopHookActive short-circuits everything above: it means a block printed
// here would be silently ignored — pi's bridge already spent this run's one
// continuation (pi_bridge.ts's per-run cap), or Claude Code, Codex, or Grok
// already forced one. Render reports that honestly — nothing printed,
// Enforced true only for Abstain — rather than claiming an enforcement the
// engine cannot act on.
func renderTurnEnd(in Input, block func(reason, advice string) Rendered) Rendered {
	if in.StopHookActive {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	switch in.Verdict {
	case Deny:
		reason := in.Reason
		if strings.TrimSpace(reason) == "" {
			// A blank reason is dropped rather than joined in front of the advice.
			reason = ""
			if strings.TrimSpace(in.Advice) == "" {
				reason = turnEndEmptyDenyReason
			}
		}
		return block(reason, in.Advice)
	case Abstain:
		return Rendered{Enforced: true}
	default: // Ask, Allow
		return Rendered{Enforced: false}
	}
}

// renderStopBlock renders Claude Code's and Codex's Stop block: reason and
// advice join into stopResponse's one reason field, the same way
// renderPiDeny joins them into pi's.
func renderStopBlock(reason, advice string) Rendered {
	joined := joinReasonAdvice(reason, advice)
	out := stopResponse{Decision: "block", Reason: joined}
	return Rendered{Stdout: marshal(out), Enforced: true, AdviceDelivered: advice != ""}
}

// renderPiDeny joins reason and advice into Pi's one reason field, the same
// way renderCursor joins them into user_message. Advice does not get its own
// key here even though renderPi's default arm has one for a standalone
// advisory: a deny's advice rides the block reason only, so the bridge never
// also appends it to a tool result, and it is delivered exactly once.
func renderPiDeny(reason, advice string) Rendered {
	out := piResponse{Block: true, Reason: joinReasonAdvice(reason, advice)}
	return Rendered{Stdout: marshal(out), Enforced: true, AdviceDelivered: advice != ""}
}

// joinReasonAdvice joins a non-empty reason and advice into a block's one
// reason field (pi's block, Claude Code/Codex's Stop block).
func joinReasonAdvice(reason, advice string) string {
	var message []string
	if reason != "" {
		message = append(message, reason)
	}
	if advice != "" {
		message = append(message, advice)
	}
	return strings.Join(message, "\n\n")
}

// renderPiAdvisoryOnly renders Pi's standalone advisory on the events where the
// bridge has a channel to the model — an injected message after session_start,
// an appended block on tool_result — but no decision channel. Reason is dropped
// for the same reason renderClaudeCodeAdvisoryOnly drops it: there is nowhere
// to put it, so a non-Abstain verdict here is recorded unenforced.
func renderPiAdvisoryOnly(in Input) Rendered {
	if in.Advice == "" {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	out := piResponse{Advisory: in.Advice}
	return Rendered{Stdout: marshal(out), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
}

// renderAgyPreTool prints nothing. The agy-PreToolUse.json notes record three
// probes: empty stdout left the tool running, non-JSON stdout blocked it, and
// a killed hook blocked it. A channel that blocks on non-JSON or on a killed
// hook is not an active guard. deny, ask, allow, and abstain all print
// nothing — in particular not {"decision":"deny"}, {"decision":"ask"}, or
// "allow" — and Enforced is false for all four. Advice would have ridden the
// deny reason, so it is not printed either.
func renderAgyPreTool(Input) Rendered {
	return Rendered{}
}

// renderAgyContinue renders agy's Stop deny: {"decision":"continue","reason":...}.
// Reason and advice join into the one reason field, the same way
// renderStopBlock joins them. renderTurnEnd supplies the reason, including
// the empty-reason stand-in, and skips this call when StopHookActive is set.
func renderAgyContinue(reason, advice string) Rendered {
	out := agyContinueResponse{Decision: "continue", Reason: joinReasonAdvice(reason, advice)}
	return Rendered{Stdout: marshal(out), Enforced: true, AdviceDelivered: advice != ""}
}

// renderAgyAdvisoryOnly renders overwriteResult on agy post_tool, the advisory
// slot with no decision slot. A non-abstain verdict is recorded unenforced.
// Reason has no channel here and is dropped. Empty advice prints nothing.
func renderAgyAdvisoryOnly(in Input) Rendered {
	if in.Advice == "" {
		return Rendered{Enforced: in.Verdict == Abstain}
	}
	out := agyOverwrite{OverwriteResult: in.Advice}
	return Rendered{Stdout: marshal(out), Enforced: in.Verdict == Abstain, AdviceDelivered: true}
}

// marshal cannot fail here: every field of every response struct is a string.
// Dropping the error keeps Render total rather than handing the security path
// an error case with no sound fallback.
func marshal(v any) []byte {
	out, _ := json.Marshal(v)
	return out
}

package render

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/noamsto/hookyard/internal/atomicfile"
	"github.com/noamsto/hookyard/internal/manifest"
	"github.com/noamsto/hookyard/internal/vocab"
)

// agyHookName is the single hook name WriteAgy owns inside an agy hooks
// document. The document is a map of hook name to event config, so this is a
// top-level key, not a key under "hooks".
const agyHookName = "hookyard"

// agyHandler is one command handler, the flat shape SessionStart, Stop, and
// the invocation events use, and the element of a matcher group's hooks array.
type agyHandler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// agyGroup is one PreToolUse or PostToolUse matcher group. Matcher is never
// empty: agy spells "every tool" as "*".
type agyGroup struct {
	Matcher string       `json:"matcher"`
	Hooks   []agyHandler `json:"hooks"`
}

// WriteAgy renders entries into an agy hooks document.
//
// PreToolUse and PostToolUse are matcher groups. Every other event is a flat
// handler list. An empty matcher is "*", which is how agy spells every tool.
// A matcher that names write_file also names edit_file: NativeMatcher emits
// one native per normalized tool, and edit_file stays out of that table so
// inbound mapping stays injective, but agy matches the tool name literally, so
// the group lists both or an edit never reaches a Write guard.
//
// The strip walks every hook name. A handler can move between names between
// versions, and a strip scoped to "hookyard" would leave the old copy firing.
// An empty plan that strips nothing takes no rename and does not create a
// missing file. A file that is not a JSON object is refused.
func WriteAgy(path string, entries []Entry) error {
	raw, err := os.ReadFile(path) //nolint:gosec // path is operator config or derived from the state dir, never request input
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	root, err := parseObject(raw)
	if err != nil {
		return fmt.Errorf("%s is not valid JSON, refusing to overwrite it: %w", path, err)
	}

	stripped := false
	for _, name := range append([]string(nil), root.keys...) {
		value, _ := root.get(name)
		next, did, err := stripAgyHookName(value)
		if err != nil {
			return fmt.Errorf("%s has a %s config hookyard cannot read, refusing to overwrite it: %w", path, name, err)
		}
		if !did {
			continue
		}
		stripped = true
		if len(next.keys) == 0 {
			root.delete(name)
			continue
		}
		compact, err := next.marshalCompact()
		if err != nil {
			return err
		}
		if err := root.set(name, json.RawMessage(compact)); err != nil {
			return err
		}
	}

	if len(entries) == 0 && !stripped {
		return nil
	}
	if len(entries) > 0 {
		if err := addAgyEntries(root, entries); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}

	out, err := root.marshalIndent()
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return atomicfile.Write(path, out, mode)
}

func agyEventGrouped(event string) bool {
	return event == "PreToolUse" || event == "PostToolUse"
}

// agyMatcher renders the matcher a grouped event carries. Empty watches every
// tool. write_file gains edit_file beside it, appended so the native order
// BuildPlan already sorted stays intact.
func agyMatcher(matcher string) string {
	if matcher == "" {
		return "*"
	}
	if matcherHas(matcher, "write_file") && !matcherHas(matcher, "edit_file") {
		return matcher + "|edit_file"
	}
	return matcher
}

func matcherHas(matcher, name string) bool {
	for part := range strings.SplitSeq(matcher, "|") {
		if part == name {
			return true
		}
	}
	return false
}

func addAgyEntries(root *object, entries []Entry) error {
	var hookyard *object
	if raw, ok := root.get(agyHookName); ok {
		parsed, err := parseObject(raw)
		if err != nil {
			return err
		}
		hookyard = parsed
	} else {
		parsed, err := parseObject(nil)
		if err != nil {
			return err
		}
		hookyard = parsed
	}
	for _, e := range entries {
		item, err := marshalAgyEntry(e)
		if err != nil {
			return err
		}
		if err := appendRawItem(hookyard, e.Event, item); err != nil {
			return err
		}
	}
	if len(hookyard.keys) == 0 {
		root.delete(agyHookName)
		return nil
	}
	compact, err := hookyard.marshalCompact()
	if err != nil {
		return err
	}
	return root.set(agyHookName, json.RawMessage(compact))
}

func marshalAgyEntry(e Entry) (json.RawMessage, error) {
	if agyEventGrouped(e.Event) {
		return json.Marshal(agyGroup{
			Matcher: agyMatcher(e.Matcher),
			Hooks: []agyHandler{{
				Type:    "command",
				Command: e.Command,
				Timeout: EmittedTimeoutSeconds,
			}},
		})
	}
	return json.Marshal(agyHandler{
		Type:    "command",
		Command: e.Command,
		Timeout: EmittedTimeoutSeconds,
	})
}

// stripAgyHookName removes handlers whose command contains Marker from one
// hook name's event config. Grouped events lose individual hooks and drop a
// group that loses all of them; flat events drop the handler object itself.
func stripAgyHookName(raw json.RawMessage) (*object, bool, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return nil, false, err
	}
	stripped := false
	for _, event := range append([]string(nil), obj.keys...) {
		eventRaw, _ := obj.get(event)
		var items []json.RawMessage
		if err := json.Unmarshal(eventRaw, &items); err != nil {
			return nil, false, fmt.Errorf("event %s: %w", event, err)
		}
		kept := make([]json.RawMessage, 0, len(items))
		changed := false
		if agyEventGrouped(event) {
			for _, item := range items {
				next, removed, err := stripCommandGroup(item)
				if err != nil {
					return nil, false, fmt.Errorf("event %s: %w", event, err)
				}
				if removed {
					stripped = true
					changed = true
				}
				if next == nil {
					continue
				}
				kept = append(kept, next)
			}
		} else {
			for _, item := range items {
				drop, err := handlerCarriesMarker(item)
				if err != nil {
					return nil, false, fmt.Errorf("event %s: %w", event, err)
				}
				if drop {
					stripped = true
					changed = true
					continue
				}
				kept = append(kept, item)
			}
		}
		if !changed {
			continue
		}
		if len(kept) == 0 {
			obj.delete(event)
			continue
		}
		if err := obj.set(event, kept); err != nil {
			return nil, false, err
		}
	}
	return obj, stripped, nil
}

// stripCommandGroup removes Marker handlers from one matcher group. next is
// nil when the group has no handlers left. A group that loses nothing is
// returned unchanged, so a foreign field on it survives byte for byte until
// the outer indent.
func stripCommandGroup(group json.RawMessage) (json.RawMessage, bool, error) {
	obj, err := parseObject(group)
	if err != nil {
		return nil, false, err
	}
	hooksRaw, ok := obj.get("hooks")
	if !ok {
		return nil, false, fmt.Errorf("matcher group has no hooks array")
	}
	var inherited []json.RawMessage
	if err := json.Unmarshal(hooksRaw, &inherited); err != nil {
		return nil, false, fmt.Errorf("matcher group hooks: %w", err)
	}
	kept := make([]json.RawMessage, 0, len(inherited))
	removed := false
	for _, hook := range inherited {
		drop, err := handlerCarriesMarker(hook)
		if err != nil {
			return nil, false, err
		}
		if drop {
			removed = true
			continue
		}
		kept = append(kept, hook)
	}
	if !removed {
		return group, false, nil
	}
	if len(kept) == 0 {
		return nil, true, nil
	}
	next, err := claudeGroupKeeping(group, kept)
	if err != nil {
		return nil, false, err
	}
	return next, true, nil
}

func handlerCarriesMarker(raw json.RawMessage) (bool, error) {
	command, err := claudeHookCommand(raw)
	if err != nil {
		return false, err
	}
	return strings.Contains(command, Marker), nil
}

func appendRawItem(obj *object, key string, item json.RawMessage) error {
	var items []json.RawMessage
	if raw, ok := obj.get(key); ok {
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
	}
	return obj.set(key, append(items, item))
}

// AgyPluginCommand is the shell command a built agy plugin runs for one
// canonical event. The binary is relative to the directory that holds
// hooks.json, which is agy's cwd for the hook. event is the manifest event
// (pre_tool), not the native key. The shell expands PLUGIN_ROOT; agy does
// not substitute it first. engine is the plan key buildPlan passes and is
// not interpolated: the registration is always agy.
func AgyPluginCommand(_ vocab.Engine, event string) string {
	return fmt.Sprintf(`./%s route --registered-for %s --event %s --plugin-root "$PLUGIN_ROOT"`,
		PluginLauncher, vocab.Agy, event)
}

// AgyPlan renders handlers into agy's built-plugin entries. The command is
// AgyPluginCommand, so --event stays the canonical name.
func AgyPlan(handlers []manifest.Handler) ([]Entry, error) {
	plan, err := buildPlan(handlers, AgyPluginCommand)
	if err != nil {
		return nil, err
	}
	return plan[vocab.Agy], nil
}

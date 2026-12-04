package render

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/noamsto/hookyard/internal/atomicfile"
)

// grokEventKeys translates the cursor-native event BuildPlan stores into the
// key Grok's native hooks file uses. Grok runs these PascalCase keys. A cursor
// camelCase key left in the file is a hook Grok does not run, so anything
// outside the table is dropped rather than copied through.
var grokEventKeys = map[string]string{
	"sessionStart":       "SessionStart",
	"beforeSubmitPrompt": "UserPromptSubmit",
	"preToolUse":         "PreToolUse",
	"postToolUse":        "PostToolUse",
	"preCompact":         "PreCompact",
	"stop":               "Stop",
}

// grokHook is one command inside a Grok matcher group. The shape is the
// Claude-shaped group Grok's native file uses.
type grokHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// grokGroup is one matcher group. An empty matcher is omitted: that is the
// cursor matcher copied through, not a wildcard rewritten into "*".
type grokGroup struct {
	Matcher string     `json:"matcher,omitempty"`
	Hooks   []grokHook `json:"hooks"`
}

// WriteGrok renders entries into one Grok-native hooks file,
// {"hooks": {<Grok key>: [{matcher, hooks:[...]}]}}.
//
// Entry.Event is the cursor-native key BuildPlan stores. Each one is
// translated through grokEventKeys; any other event is dropped. The matcher
// string is copied as BuildPlan produced it — Grok's own aliases make Shell,
// Read, and Write match its tools, so the matcher is not rewritten.
//
// The strip, the refusal of a non-object, and the empty-plan rule match
// WriteAgy: a marker command is removed under every event key, a file that is
// not a JSON object is refused, and an empty plan that strips nothing takes
// no rename and does not create a missing file.
func WriteGrok(path string, entries []Entry) error {
	raw, err := os.ReadFile(path) //nolint:gosec // path is operator config or derived from the state dir, never request input
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	root, err := parseObject(raw)
	if err != nil {
		return fmt.Errorf("%s is not valid JSON, refusing to overwrite it: %w", path, err)
	}

	hooks, stripped, err := loadGrokHooks(root)
	if err != nil {
		return fmt.Errorf("%s has a hooks key hookyard cannot read, refusing to overwrite it: %w", path, err)
	}

	translated := translateGrokEntries(entries)
	if len(translated) == 0 && !stripped {
		return nil
	}
	for _, e := range translated {
		group, err := json.Marshal(grokGroup{
			Matcher: e.Matcher,
			Hooks: []grokHook{{
				Type:    "command",
				Command: e.Command,
				Timeout: EmittedTimeoutSeconds,
			}},
		})
		if err != nil {
			return err
		}
		if err := appendRawItem(hooks, e.Event, group); err != nil {
			return fmt.Errorf("%s has a %s hook list hookyard cannot read, refusing to overwrite it: %w", path, e.Event, err)
		}
	}

	if len(hooks.keys) == 0 {
		root.delete("hooks")
	} else {
		compact, err := hooks.marshalCompact()
		if err != nil {
			return err
		}
		if err := root.set("hooks", json.RawMessage(compact)); err != nil {
			return err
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

func translateGrokEntries(entries []Entry) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		key, ok := grokEventKeys[e.Event]
		if !ok {
			continue
		}
		e.Event = key
		out = append(out, e)
	}
	return out
}

func loadGrokHooks(root *object) (*object, bool, error) {
	raw, ok := root.get("hooks")
	if !ok {
		obj, err := parseObject(nil)
		return obj, false, err
	}
	obj, err := parseObject(raw)
	if err != nil {
		return nil, false, err
	}
	stripped, err := stripGrokHooks(obj)
	if err != nil {
		return nil, false, err
	}
	return obj, stripped, nil
}

// stripGrokHooks removes Marker handlers from every event under hooks. The
// walk is the whole object so a handler that moves between events does not
// leave its old registration behind.
func stripGrokHooks(hooks *object) (bool, error) {
	stripped := false
	for _, event := range append([]string(nil), hooks.keys...) {
		raw, _ := hooks.get(event)
		var groups []json.RawMessage
		if err := json.Unmarshal(raw, &groups); err != nil {
			return false, fmt.Errorf("event %s: %w", event, err)
		}
		kept := make([]json.RawMessage, 0, len(groups))
		changed := false
		for _, group := range groups {
			next, removed, err := stripCommandGroup(group)
			if err != nil {
				return false, fmt.Errorf("event %s: %w", event, err)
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
		if !changed {
			continue
		}
		if len(kept) == 0 {
			hooks.delete(event)
			continue
		}
		if err := hooks.set(event, kept); err != nil {
			return false, err
		}
	}
	return stripped, nil
}

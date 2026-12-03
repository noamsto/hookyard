package render

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/manifest"
	"github.com/noamsto/hookyard/internal/vocab"
)

func TestWriteAgyEmptyMatchWritesStar(t *testing.T) {
	handlers := []manifest.Handler{{
		ID:      "a",
		Events:  []string{vocab.PreTool, vocab.PostTool},
		Engines: []string{"agy"},
	}}
	plan := agyPlan(t, handlers)
	for _, e := range plan {
		if e.Matcher != "" {
			t.Fatalf("BuildPlan matcher = %q, want empty", e.Matcher)
		}
	}
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := WriteAgy(path, plan); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		if got := agyGroupMatcher(t, path, event); got != "*" {
			t.Errorf("%s matcher = %q, want *", event, got)
		}
	}
}

func TestWriteAgyBashOnlyWritesRunCommand(t *testing.T) {
	handlers := []manifest.Handler{{
		ID:      "a",
		Events:  []string{vocab.PreTool},
		Engines: []string{"agy"},
		Match:   []string{"Bash"},
	}}
	plan := agyPlan(t, handlers)
	if plan[0].Matcher != "run_command" {
		t.Fatalf("BuildPlan matcher = %q, want run_command", plan[0].Matcher)
	}
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := WriteAgy(path, plan); err != nil {
		t.Fatal(err)
	}
	if got := agyGroupMatcher(t, path, "PreToolUse"); got != "run_command" {
		t.Errorf("matcher = %q, want run_command", got)
	}
}

func TestWriteAgyWriteMatchWritesWriteFileAndEditFile(t *testing.T) {
	handlers := []manifest.Handler{{
		ID:      "a",
		Events:  []string{vocab.PreTool, vocab.PostTool},
		Engines: []string{"agy"},
		Match:   []string{"Write"},
	}}
	plan := agyPlan(t, handlers)
	for _, e := range plan {
		if e.Matcher != "write_file" {
			t.Fatalf("%s BuildPlan matcher = %q, want write_file", e.Event, e.Matcher)
		}
	}
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := WriteAgy(path, plan); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		if got := agyGroupMatcher(t, path, event); got != "write_file|edit_file" {
			t.Errorf("%s matcher = %q, want write_file|edit_file", event, got)
		}
	}
	first := readFile(t, path)
	if err := WriteAgy(path, plan); err != nil {
		t.Fatal(err)
	}
	if second := readFile(t, path); second != first {
		t.Errorf("second write differs\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

// A matcher that already names edit_file keeps that single alternative.
func TestWriteAgyDoesNotDoubleEditFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	entries := []Entry{{
		Event:   "PreToolUse",
		Matcher: "write_file|edit_file",
		Command: "/x/bin/hookyard route --event pre_tool",
	}}
	if err := WriteAgy(path, entries); err != nil {
		t.Fatal(err)
	}
	if got := agyGroupMatcher(t, path, "PreToolUse"); got != "write_file|edit_file" {
		t.Errorf("matcher = %q, want write_file|edit_file", got)
	}
}

func TestWriteAgyFlatEventsAreHandlerLists(t *testing.T) {
	handlers := []manifest.Handler{{
		ID:      "a",
		Events:  []string{vocab.SessionStart, vocab.TurnEnd},
		Engines: []string{"agy"},
	}}
	plan := agyPlan(t, handlers)
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := WriteAgy(path, plan); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SessionStart", "Stop"} {
		row := agyFlatHandler(t, path, event)
		if row.Type != "command" || row.Timeout != 5 || !strings.Contains(row.Command, Marker) {
			t.Errorf("%s handler = %+v", event, row)
		}
	}
}

const agyForeign = `{
  "other-plugin": {
    "PreToolUse": [
      {
        "matcher": "read_file",
        "failClosed": true,
        "hooks": [
          {"type": "command", "command": "/some/other/hook", "timeout": 30}
        ]
      }
    ]
  },
  "hookyard": {
    "Stop": [
      {"command": "/keep/inside-hookyard", "type": "command", "timeout": 10, "loop_limit": 3}
    ]
  }
}
`

func TestWriteAgyForeignHookNamesSurvive(t *testing.T) {
	path := writeFixture(t, "hooks.json", agyForeign)
	entries := []Entry{{
		Event:   "PreToolUse",
		Matcher: "run_command",
		Command: "/nix/store/x/bin/hookyard route --registered-for agy --event pre_tool",
	}}
	if err := WriteAgy(path, entries); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	for _, want := range []string{
		"other-plugin",
		"/some/other/hook",
		`"failClosed": true`,
		"/keep/inside-hookyard",
		`"loop_limit": 3`,
		"--registered-for agy",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n--- got ---\n%s", want, got)
		}
	}
}

func TestWriteAgySecondWriteIsByteIdentical(t *testing.T) {
	path := writeFixture(t, "hooks.json", agyForeign)
	entries := []Entry{{
		Event:   "PreToolUse",
		Matcher: "run_command",
		Command: "/nix/store/x/bin/hookyard route --registered-for agy --event pre_tool",
	}}
	if err := WriteAgy(path, entries); err != nil {
		t.Fatal(err)
	}
	first := readFile(t, path)
	if err := WriteAgy(path, entries); err != nil {
		t.Fatal(err)
	}
	if second := readFile(t, path); second != first {
		t.Errorf("second write differs\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
	if n := strings.Count(readFile(t, path), Marker); n != 1 {
		t.Errorf("want one hookyard command, got %d\n%s", n, readFile(t, path))
	}
}

func TestWriteAgyRefusesMalformedJSON(t *testing.T) {
	path := writeFixture(t, "hooks.json", "{not json")
	before := readFile(t, path)
	err := WriteAgy(path, []Entry{{Event: "PreToolUse", Command: "/x/bin/hookyard route"}})
	if err == nil {
		t.Fatal("want an error for a malformed inherited file, got nil")
	}
	if got := readFile(t, path); got != before {
		t.Error("refusing to parse still modified the file")
	}
}

func TestWriteAgyRefusesNonObjectJSON(t *testing.T) {
	cases := []string{`[]`, `"hooks"`, `{"enabled": true}`}
	for _, content := range cases {
		t.Run(content, func(t *testing.T) {
			path := writeFixture(t, "hooks.json", content)
			before := readFile(t, path)
			err := WriteAgy(path, []Entry{{Event: "Stop", Command: "/x/bin/hookyard route"}})
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if got := readFile(t, path); got != before {
				t.Error("refusing to parse still modified the file")
			}
		})
	}
}

func TestWriteAgyOnAnEmptyPlanWithNoFileWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if err := WriteAgy(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("want no hooks.json created, got stat err: %v", err)
	}
}

func TestWriteAgyOnAnEmptyPlanWithNoMarkerLeavesTheFileByteIdentical(t *testing.T) {
	path := writeFixture(t, "hooks.json", agyForeign)
	before := readFile(t, path)
	if err := WriteAgy(path, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != before {
		t.Errorf("file was rewritten with nothing to add or strip\n--- before ---\n%s\n--- got ---\n%s", before, got)
	}
}

func TestWriteAgyStripsMarkerUnderEveryHookName(t *testing.T) {
	const stale = `{
  "other-plugin": {
    "PreToolUse": [
      {
        "matcher": "read_file",
        "failClosed": true,
        "hooks": [
          {"type": "command", "command": "/x/bin/hookyard route --event pre_tool", "timeout": 5},
          {"type": "command", "command": "/keep/grouped", "timeout": 10}
        ]
      }
    ],
    "Stop": [
      {"type": "command", "command": "/x/bin/hookyard route --event stop", "timeout": 5},
      {"type": "command", "command": "/keep/me", "timeout": 10, "loop_limit": 3}
    ]
  },
  "hookyard": {
    "SessionStart": [
      {"type": "command", "command": "/x/bin/hookyard route --event session_start", "timeout": 5}
    ]
  }
}
`
	path := writeFixture(t, "hooks.json", stale)
	if err := WriteAgy(path, nil); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	if strings.Contains(got, Marker) {
		t.Errorf("marker survived\n--- got ---\n%s", got)
	}
	for _, want := range []string{"other-plugin", "/keep/grouped", "/keep/me", `"failClosed": true`, `"loop_limit": 3`, "read_file"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n--- got ---\n%s", want, got)
		}
	}
	if strings.Contains(got, "hookyard") {
		t.Errorf("emptied hookyard name survived\n--- got ---\n%s", got)
	}
}

func agyPlan(t *testing.T, handlers []manifest.Handler) []Entry {
	t.Helper()
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan[vocab.Agy]) == 0 {
		t.Fatal("no agy entries planned")
	}
	return plan[vocab.Agy]
}

func agyEvents(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, path)), &root); err != nil {
		t.Fatalf("agy file: %v\n%s", err, readFile(t, path))
	}
	raw, ok := root[agyHookName]
	if !ok {
		t.Fatalf("no %s key\n%s", agyHookName, readFile(t, path))
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal(raw, &events); err != nil {
		t.Fatalf("hookyard: %v\n%s", err, raw)
	}
	return events
}

func agyGroupMatcher(t *testing.T, path, event string) string {
	t.Helper()
	var groups []struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	}
	raw := agyEvents(t, path)[event]
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatalf("%s: %v\n%s", event, err, raw)
	}
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		t.Fatalf("%s: want one group with one hook, got %+v", event, groups)
	}
	hook := groups[0].Hooks[0]
	if hook.Type != "command" || hook.Timeout != 5 || !strings.Contains(hook.Command, Marker) {
		t.Fatalf("%s hook = %+v", event, hook)
	}
	return groups[0].Matcher
}

func agyFlatHandler(t *testing.T, path, event string) struct {
	Type    string
	Command string
	Timeout int
} {
	t.Helper()
	var rows []struct {
		Type    string          `json:"type"`
		Command string          `json:"command"`
		Timeout int             `json:"timeout"`
		Matcher string          `json:"matcher"`
		Hooks   json.RawMessage `json:"hooks"`
	}
	raw := agyEvents(t, path)[event]
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("%s: %v\n%s", event, err, raw)
	}
	if len(rows) != 1 {
		t.Fatalf("%s: want one handler, got %+v", event, rows)
	}
	if rows[0].Matcher != "" || len(rows[0].Hooks) != 0 {
		t.Fatalf("%s is not a flat handler: %+v", event, rows[0])
	}
	return struct {
		Type    string
		Command string
		Timeout int
	}{rows[0].Type, rows[0].Command, rows[0].Timeout}
}

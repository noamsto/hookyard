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

func TestWriteGrokRendersCanonicalEventsFromBuildPlan(t *testing.T) {
	handlers := make([]manifest.Handler, 0, len(vocab.CanonicalEvents)+1)
	for _, event := range vocab.CanonicalEvents {
		handlers = append(handlers, manifest.Handler{
			ID:      event,
			Events:  []string{event},
			Engines: []string{"cursor"},
			Match:   []string{"Bash", "Write"},
		})
	}
	// Outside the Grok table. BuildPlan emits it for cursor; WriteGrok drops it.
	handlers = append(handlers, manifest.Handler{
		ID:      "shell",
		Events:  []string{"cursor:beforeShellExecution"},
		Engines: []string{"cursor"},
		Match:   []string{"Bash", "Write"},
	})
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	entries := plan[vocab.Cursor]
	if len(entries) != len(vocab.CanonicalEvents)+1 {
		t.Fatalf("want %d cursor entries, got %d: %+v", len(vocab.CanonicalEvents)+1, len(entries), entries)
	}

	dir := t.TempDir()
	grokPath := filepath.Join(dir, "hookyard.json")
	cursorPath := filepath.Join(dir, "hooks.json")
	if err := WriteGrok(grokPath, entries); err != nil {
		t.Fatal(err)
	}
	if err := WriteCursor(cursorPath, entries); err != nil {
		t.Fatal(err)
	}

	grokDoc := grokHooks(t, grokPath)
	cursorDoc := cursorHooks(t, cursorPath)

	want := []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PreCompact", "Stop"}
	if len(grokDoc) != len(want) {
		t.Fatalf("want %d grok keys, got %d: %v", len(want), len(grokDoc), grokKeyNames(grokDoc))
	}
	for _, key := range want {
		if _, ok := grokDoc[key]; !ok {
			t.Errorf("grok file missing %q", key)
		}
	}
	for _, absent := range []string{"beforeSubmitPrompt", "stop", "sessionStart", "preToolUse", "postToolUse", "preCompact", "beforeShellExecution"} {
		if _, ok := grokDoc[absent]; ok {
			t.Errorf("grok file has cursor key %q", absent)
		}
	}
	if _, ok := grokDoc["UserPromptSubmit"]; !ok {
		t.Error("beforeSubmitPrompt did not become UserPromptSubmit")
	}
	if _, ok := grokDoc["Stop"]; !ok {
		t.Error("stop did not become Stop")
	}
	if _, ok := cursorDoc["beforeShellExecution"]; !ok {
		t.Fatal("cursor file missing beforeShellExecution, so the drop is not WriteGrok's")
	}

	byCursorEvent := map[string]string{}
	for _, e := range entries {
		byCursorEvent[e.Event] = e.Command
	}
	for cursorKey, grokKey := range grokEventKeys {
		groups := grokDoc[grokKey]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: %+v", grokKey, groups)
		}
		hook := groups[0].Hooks[0]
		if hook.Command != byCursorEvent[cursorKey] {
			t.Errorf("%s command = %q, want %q", grokKey, hook.Command, byCursorEvent[cursorKey])
		}
		if groups[0].Matcher != "Shell|Write" {
			t.Errorf("%s matcher = %q, want Shell|Write", grokKey, groups[0].Matcher)
		}
		if hook.Type != "command" || hook.Timeout != 5 {
			t.Errorf("%s hook = %+v", grokKey, hook)
		}
	}

	grokGroups := grokDoc["PreToolUse"]
	if len(grokGroups) != 1 || len(grokGroups[0].Hooks) != 1 {
		t.Fatalf("PreToolUse: %+v", grokGroups)
	}
	cursorRows, ok := cursorDoc["preToolUse"]
	if !ok || len(cursorRows) != 1 {
		t.Fatalf("preToolUse: %+v", cursorRows)
	}
	grokPre := grokGroups[0].Hooks[0].Command
	cursorPre := cursorRows[0].Command
	if grokPre != cursorPre {
		t.Errorf("pre_tool command differs\ngrok:   %s\ncursor: %s", grokPre, cursorPre)
	}
	if !strings.Contains(grokPre, "--event pre_tool") {
		t.Errorf("command %q is not the pre_tool registration", grokPre)
	}

	first := readFile(t, grokPath)
	if err := WriteGrok(grokPath, entries); err != nil {
		t.Fatal(err)
	}
	if second := readFile(t, grokPath); second != first {
		t.Errorf("second write differs\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestWriteGrokDropsEventsOutsideTheTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hookyard.json")
	err := WriteGrok(path, []Entry{{
		Event:   "beforeShellExecution",
		Matcher: "Shell",
		Command: "/x/bin/hookyard route --event beforeShellExecution",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("dropped every entry but created a file (stat %v)", err)
	}
}

func TestWriteGrokRefusesMalformedJSON(t *testing.T) {
	path := writeFixture(t, "hookyard.json", "{not json")
	before := readFile(t, path)
	err := WriteGrok(path, []Entry{{Event: "preToolUse", Command: "/x/bin/hookyard route"}})
	if err == nil {
		t.Fatal("want an error for a malformed inherited file, got nil")
	}
	if got := readFile(t, path); got != before {
		t.Error("refusing to parse still modified the file")
	}
}

func TestWriteGrokRefusesNonObjectJSON(t *testing.T) {
	for _, content := range []string{`[]`, `{"hooks": []}`} {
		t.Run(content, func(t *testing.T) {
			path := writeFixture(t, "hookyard.json", content)
			before := readFile(t, path)
			err := WriteGrok(path, []Entry{{Event: "preToolUse", Command: "/x/bin/hookyard route"}})
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if got := readFile(t, path); got != before {
				t.Error("refusing to parse still modified the file")
			}
		})
	}
}

func TestWriteGrokOnAnEmptyPlanWithNoFileWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hookyard.json")
	if err := WriteGrok(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("want no file created, got stat err: %v", err)
	}
}

func TestWriteGrokOnAnEmptyPlanWithNoMarkerLeavesTheFileByteIdentical(t *testing.T) {
	const inherited = `{
  "version": 1,
  "hooks": {
    "SessionStart": [
      {"matcher": "startup", "hooks": [{"type": "command", "command": "/keep/session", "timeout": 10}]}
    ]
  }
}
`
	path := writeFixture(t, "hookyard.json", inherited)
	before := readFile(t, path)
	if err := WriteGrok(path, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != before {
		t.Errorf("file was rewritten with nothing to add or strip\n--- before ---\n%s\n--- got ---\n%s", before, got)
	}
}

func TestWriteGrokStripsMarkerUnderEveryEvent(t *testing.T) {
	const stale = `{
  "version": 1,
  "hooks": {
    "preToolUse": [
      {"matcher": "Shell", "hooks": [{"type": "command", "command": "/x/bin/hookyard route --event pre_tool", "timeout": 5}]}
    ],
    "Stop": [
      {
        "failClosed": true,
        "hooks": [
          {"type": "command", "command": "/x/bin/hookyard route --event stop", "timeout": 5},
          {"type": "command", "command": "/keep/me", "timeout": 10}
        ]
      }
    ],
    "SessionStart": [
      {"matcher": "startup", "hooks": [{"type": "command", "command": "/keep/session", "timeout": 10}]}
    ]
  }
}
`
	path := writeFixture(t, "hookyard.json", stale)
	if err := WriteGrok(path, nil); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	if strings.Contains(got, Marker) {
		t.Errorf("marker survived\n--- got ---\n%s", got)
	}
	for _, want := range []string{`"version": 1`, "/keep/me", "/keep/session", `"failClosed": true`, "startup"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q\n--- got ---\n%s", want, got)
		}
	}
	if strings.Contains(got, "preToolUse") {
		t.Errorf("emptied cursor event survived\n--- got ---\n%s", got)
	}
}

type grokGroupJSON struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	} `json:"hooks"`
}

type cursorRowJSON struct {
	Command string `json:"command"`
	Matcher string `json:"matcher"`
}

func grokHooks(t *testing.T, path string) map[string][]grokGroupJSON {
	t.Helper()
	var doc struct {
		Hooks map[string][]grokGroupJSON `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("grok file: %v\n%s", err, readFile(t, path))
	}
	return doc.Hooks
}

func cursorHooks(t *testing.T, path string) map[string][]cursorRowJSON {
	t.Helper()
	var doc struct {
		Hooks map[string][]cursorRowJSON `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("cursor file: %v\n%s", err, readFile(t, path))
	}
	return doc.Hooks
}

func grokKeyNames(doc map[string][]grokGroupJSON) []string {
	names := make([]string, 0, len(doc))
	for name := range doc {
		names = append(names, name)
	}
	return names
}

package render

import (
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/manifest"
	"github.com/noamsto/hookyard/internal/vocab"
)

const routerPath = "/nix/store/abc/bin/hookyard"
const stateDir = "/nix/state/hookyard"

func TestBuildPlanRendersOneEntryPerEngineEvent(t *testing.T) {
	// Two handlers on the same event: the router is a single per-event exec, so
	// they must collapse into one entry whose matcher is their union.
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}, Match: []string{"Bash"}},
		{ID: "b", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}, Match: []string{"Read"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	entries := plan[vocab.Cursor]
	if len(entries) != 1 {
		t.Fatalf("want 1 cursor entry, got %d: %+v", len(entries), entries)
	}
	if entries[0].Event != "preToolUse" {
		t.Errorf("want preToolUse, got %q", entries[0].Event)
	}
	if entries[0].Matcher != "Read|Shell" {
		t.Errorf("want the union Read|Shell, got %q", entries[0].Matcher)
	}
}

// Cursor's pre_tool must not also register beforeShellExecution: both fire for
// one shell call on the allow path.
func TestBuildPlanRegistersOnlyPreToolUseForCursor(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}, Match: []string{"Bash"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range plan[vocab.Cursor] {
		if strings.Contains(e.Event, "beforeShell") {
			t.Errorf("pre_tool should not register %q", e.Event)
		}
	}
}

func TestBuildPlanTranslatesMatchersPerEngine(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"claude-code", "codex", "cursor"}, Match: []string{"Bash", "Write"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[vocab.Engine]string{
		vocab.ClaudeCode: "Bash|Write",
		vocab.Codex:      "Bash|apply_patch",
		vocab.Cursor:     "Shell|Write",
	}
	for engine, matcher := range want {
		if len(plan[engine]) != 1 {
			t.Fatalf("%s: want 1 entry, got %d", engine, len(plan[engine]))
		}
		if got := plan[engine][0].Matcher; got != matcher {
			t.Errorf("%s: want matcher %q, got %q", engine, matcher, got)
		}
	}
}

// A handler with no match watches every tool, which each engine spells as an
// absent matcher rather than a wildcard string.
func TestBuildPlanOmitsMatcherWhenAHandlerWatchesEveryTool(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}, Match: []string{"Bash"}},
		{ID: "b", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan[vocab.Cursor]) == 0 {
		t.Fatal("no cursor entries planned")
	}
	if got := plan[vocab.Cursor][0].Matcher; got != "" {
		t.Errorf("want no matcher once a handler watches every tool, got %q", got)
	}
}

func TestBuildPlanTagsEachRenderingWithItsEngine(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"claude-code", "cursor"}, Match: []string{"Bash"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	for engine, entries := range plan {
		want := "--registered-for " + string(engine)
		if !strings.Contains(entries[0].Command, want) {
			t.Errorf("%s: command should carry %q, got %q", engine, want, entries[0].Command)
		}
	}
}

// The marker is how every writer finds its own entries again; a router path
// without it would make the strip silently no-op and stack duplicates.
func TestBuildPlanRefusesARouterPathWithoutTheMarker(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}},
	}
	if _, err := BuildPlan(handlers, "/usr/local/libexec/hooky", stateDir); err == nil {
		t.Fatal("want an error for a router path missing the marker, got nil")
	}
}

// §9's rule, and the one `emit` makes reachable by default: install falls back
// to an absolute os.Executable(), emit forces the caller to name the path. A
// relative one resolves at hook-fire time against the agent's own working
// directory, so a file that happens to sit there stands in for the router.
func TestBuildPlanRefusesARelativeRouterPath(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"cursor"}},
	}
	_, err := BuildPlan(handlers, "result/bin/hookyard", stateDir)
	if err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("got %v, want an error about an absolute path", err)
	}
}

// The Pi bridge takes its argv from the emitted command split on " ", so a
// router path with whitespace in it reaches execFile truncated: the spawn
// fails, the bridge fails open, and every Pi hook is disarmed without a single
// error anywhere.
func TestBuildPlanRefusesARouterPathContainingWhitespace(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"pi"}},
	}
	_, err := BuildPlan(handlers, "/home/my user/bin/hookyard", stateDir)
	if err == nil || !strings.Contains(err.Error(), "whitespace") {
		t.Fatalf("got %v, want an error about whitespace", err)
	}
}

// command formats --state-dir as the trailing argv element of the same
// string the router path occupies the front of, so a state dir with
// whitespace mangles that element instead of stopping the spawn outright.
func TestBuildPlanRefusesAStateDirContainingWhitespace(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.PreTool}, Engines: []string{"pi"}},
	}
	_, err := BuildPlan(handlers, routerPath, "/nix/my state/hookyard")
	if err == nil || !strings.Contains(err.Error(), "whitespace") {
		t.Fatalf("got %v, want an error about whitespace", err)
	}
}

// ClaudeCatalogPlan's Command is the same unquoted shell command string
// BuildPlan's is, so it is exposed to the identical argv-split hazard a
// whitespace state dir creates — checkStateDir must guard this caller too,
// not just BuildPlan's.
func TestClaudeCatalogPlanRefusesAStateDirContainingWhitespace(t *testing.T) {
	_, err := ClaudeCatalogPlan(routerPath, "/nix/my state/hookyard")
	if err == nil || !strings.Contains(err.Error(), "whitespace") {
		t.Fatalf("got %v, want an error about whitespace", err)
	}
}

// D1 (docs/design/hookyard.md §11.2): canonical turn_end on pi renders to the
// settle boundary, agent_before_settle, not pi's own per-turn native.
func TestBuildPlanRendersPiTurnEndAsAgentBeforeSettle(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{vocab.TurnEnd}, Engines: []string{"pi"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan[vocab.Pi]) != 1 || plan[vocab.Pi][0].Event != "agent_before_settle" {
		t.Errorf("want one pi entry on agent_before_settle, got %+v", plan[vocab.Pi])
	}
}

// pi's per-turn turn_end has no canonical mapping any more (D1), so it is
// reachable only as the engine-scoped pi:turn_end, rendering a bridge entry
// on the native event verbatim.
func TestBuildPlanRendersPiScopedTurnEndOnTheNativeEvent(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{"pi:turn_end"}, Engines: []string{"pi"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan[vocab.Pi]) != 1 || plan[vocab.Pi][0].Event != "turn_end" {
		t.Errorf("want one pi entry on turn_end, got %+v", plan[vocab.Pi])
	}
}

func TestBuildPlanRoutesEngineScopedEventsToTheirOwnEngine(t *testing.T) {
	handlers := []manifest.Handler{
		{ID: "a", Events: []string{"cursor:beforeShellExecution"}, Engines: []string{"cursor", "codex"}, Match: []string{"Bash"}},
	}
	plan, err := BuildPlan(handlers, routerPath, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan[vocab.Cursor]) != 1 || plan[vocab.Cursor][0].Event != "beforeShellExecution" {
		t.Errorf("cursor should get the scoped event, got %+v", plan[vocab.Cursor])
	}
	if len(plan[vocab.Codex]) != 0 {
		t.Errorf("codex should get nothing from a cursor-scoped event, got %+v", plan[vocab.Codex])
	}
}

// The session-end events are engine-scoped (no canonical session_end), so each
// must render under its own engine's native key and nowhere else.
func TestBuildPlanRoutesSessionEndToItsOwnEngine(t *testing.T) {
	cases := []struct {
		event  string
		engine vocab.Engine
		native string
		other  vocab.Engine
	}{
		{"cursor:sessionEnd", vocab.Cursor, "sessionEnd", vocab.Codex},
		{"codex:SessionEnd", vocab.Codex, "SessionEnd", vocab.Cursor},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			handlers := []manifest.Handler{{
				ID:      "a",
				Events:  []string{c.event},
				Engines: []string{string(c.engine), string(c.other)},
			}}
			plan, err := BuildPlan(handlers, routerPath, stateDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan[c.engine]) != 1 || plan[c.engine][0].Event != c.native {
				t.Errorf("%s should get one %q entry, got %+v", c.engine, c.native, plan[c.engine])
			}
			if len(plan[c.other]) != 0 {
				t.Errorf("%s should get nothing from a %s-scoped event, got %+v", c.other, c.engine, plan[c.other])
			}
		})
	}
}

// edit_file stays out of the plan. NativeMatcher emits write_file alone;
// WriteAgy appends edit_file when it renders the group.
func TestBuildPlanRendersAgyMatchersWithoutEditFile(t *testing.T) {
	t.Run("bash and write", func(t *testing.T) {
		handlers := []manifest.Handler{{
			ID:      "a",
			Events:  []string{vocab.PreTool},
			Engines: []string{"agy"},
			Match:   []string{"Bash", "Write"},
		}}
		plan, err := BuildPlan(handlers, routerPath, stateDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan[vocab.Agy]) != 1 {
			t.Fatalf("want 1 agy entry, got %+v", plan[vocab.Agy])
		}
		if got := plan[vocab.Agy][0].Matcher; got != "run_command|write_file" {
			t.Errorf("want run_command|write_file, got %q", got)
		}
		if plan[vocab.Agy][0].Event != "PreToolUse" {
			t.Errorf("want PreToolUse, got %q", plan[vocab.Agy][0].Event)
		}
	})
	t.Run("every tool stays empty", func(t *testing.T) {
		handlers := []manifest.Handler{{
			ID:      "a",
			Events:  []string{vocab.PreTool},
			Engines: []string{"agy"},
		}}
		plan, err := BuildPlan(handlers, routerPath, stateDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan[vocab.Agy]) != 1 {
			t.Fatalf("want 1 agy entry, got %+v", plan[vocab.Agy])
		}
		if got := plan[vocab.Agy][0].Matcher; got != "" {
			t.Errorf("want an empty matcher, got %q", got)
		}
	})
}

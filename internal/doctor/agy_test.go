package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/render"
	"github.com/noamsto/hookyard/internal/vocab"
)

func withAgyOnPath(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func agyPaths(t *testing.T, root, agyHooks string) Paths {
	t.Helper()
	return Paths{
		ClaudeConfigDir:   filepath.Join(root, "claude"),
		CodexHome:         filepath.Join(root, "codex"),
		CursorHome:        filepath.Join(root, "cursor"),
		PiAgentDir:        filepath.Join(root, "pi"),
		AgyHooks:          agyHooks,
		GrokHooks:         filepath.Join(root, "grok-hooks.json"),
		StateDir:          filepath.Join(root, "state"),
		GenerationWitness: filepath.Join(root, "generation.json"),
	}
}

func TestAgyFindingsUnknownWhenBinaryAbsent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	findings := agyFindings(agyPaths(t, root, filepath.Join(root, "agy-hooks.json")))
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Status != Unknown {
		t.Fatalf("status = %v, want Unknown; detail=%q", f.Status, f.Detail)
	}
	if f.Engine != vocab.Agy {
		t.Errorf("engine = %v, want agy", f.Engine)
	}
	if !strings.Contains(f.Detail, "PATH") {
		t.Errorf("detail = %q, want it to say agy is not on PATH", f.Detail)
	}
	if f.Status == Pass {
		t.Errorf("absent binary must not pass: %+v", f)
	}
}

func TestAgyFindingsFailWhenMarkerMissing(t *testing.T) {
	withAgyOnPath(t)
	root := t.TempDir()
	hooks := filepath.Join(root, "agy-hooks.json")
	if err := os.WriteFile(hooks, []byte(`{"other":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	findings := agyFindings(agyPaths(t, root, hooks))
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", f.Status, f.Detail)
	}
	if f.Fix != "Run hookyard install." {
		t.Errorf("fix = %q, want hookyard install", f.Fix)
	}
	if strings.Contains(f.Detail, "guards are not active") {
		t.Errorf("detail = %q, a missing marker must not report the unenforced pass", f.Detail)
	}
}

func TestAgyFindingsFailWhenFileMissing(t *testing.T) {
	withAgyOnPath(t)
	root := t.TempDir()
	hooks := filepath.Join(root, "agy-hooks.json")

	f := agyFindings(agyPaths(t, root, hooks))[0]
	if f.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", f.Status, f.Detail)
	}
	if f.Fix != "Run hookyard install." {
		t.Errorf("fix = %q, want hookyard install", f.Fix)
	}
}

func TestAgyFindingsPassSaysGuardsAreNotActive(t *testing.T) {
	withAgyOnPath(t)
	root := t.TempDir()
	router := writeRouterBinary(t, root, true)
	hooks := filepath.Join(root, "agy-hooks.json")
	if err := render.WriteAgy(hooks, []render.Entry{{
		Event:   "PreToolUse",
		Command: routedCommand(router, vocab.Agy, filepath.Join(root, "state")),
	}}); err != nil {
		t.Fatal(err)
	}

	findings := agyFindings(agyPaths(t, root, hooks))
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Status != Pass {
		t.Fatalf("status = %v, want Pass; detail=%q", f.Status, f.Detail)
	}
	if !strings.Contains(f.Detail, "guards are not active") {
		t.Errorf("detail = %q, want it to say guards are not active", f.Detail)
	}
	if strings.Contains(f.Detail, "guards are active") {
		t.Errorf("detail = %q, must not report guards as active", f.Detail)
	}
}

func TestAgyFindingsFailWhenRouterIsNotExecutable(t *testing.T) {
	withAgyOnPath(t)
	root := t.TempDir()
	router := writeRouterBinary(t, root, false)
	hooks := filepath.Join(root, "agy-hooks.json")
	if err := render.WriteAgy(hooks, []render.Entry{{
		Event:   "PreToolUse",
		Command: routedCommand(router, vocab.Agy, filepath.Join(root, "state")),
	}}); err != nil {
		t.Fatal(err)
	}

	f := agyFindings(agyPaths(t, root, hooks))[0]
	if f.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", f.Status, f.Detail)
	}
	if strings.Contains(f.Detail, "guards are not active") {
		t.Errorf("detail = %q, a non-executable router must not pass", f.Detail)
	}
}

func TestAgyRunAppendsOneUnknownFindingWhenBinaryIsAbsent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	var agy []Finding
	for _, f := range Run(agyPaths(t, root, filepath.Join(root, "agy-hooks.json")), root) {
		if f.Engine == vocab.Agy {
			agy = append(agy, f)
		}
	}
	if len(agy) != 1 {
		t.Fatalf("got %d agy findings, want 1: %+v", len(agy), agy)
	}
	if agy[0].Status != Unknown {
		t.Fatalf("status = %v, want Unknown; detail=%q", agy[0].Status, agy[0].Detail)
	}
}

func TestAgyAndGrokHooksRecoverStateDir(t *testing.T) {
	root := t.TempDir()
	agy := filepath.Join(root, "agy-hooks.json")
	grok := filepath.Join(root, "grok-hooks.json")
	stateA := filepath.Join(root, "from-agy")
	stateB := filepath.Join(root, "from-grok")
	writeFile(t, agy, []byte(`{"hookyard":{"PreToolUse":[{"command":"/tmp/bin/hookyard route --registered-for agy --event pre_tool --state-dir `+stateA+`"}]}}`))
	writeFile(t, grok, []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"/tmp/bin/hookyard route --registered-for cursor --event pre_tool --state-dir `+stateB+`"}]}]}}`))

	got := recoverStateDir(Paths{
		ClaudeConfigDir:   filepath.Join(root, "claude"),
		CodexHome:         filepath.Join(root, "codex"),
		CursorHome:        filepath.Join(root, "cursor"),
		PiAgentDir:        filepath.Join(root, "pi"),
		AgyHooks:          agy,
		GrokHooks:         grok,
		GenerationWitness: filepath.Join(root, "generation.json"),
	}, claudeSources{})
	if len(got) != 2 || got[0] != stateA || got[1] != stateB {
		t.Fatalf("recoverStateDir = %v, want [%s %s]", got, stateA, stateB)
	}
}

func TestDefaultPathsSetsAgyAndGrokHooks(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.AgyHooks != filepath.Join(home, ".gemini", "config", "hooks.json") {
		t.Errorf("AgyHooks = %q", p.AgyHooks)
	}
	if p.GrokHooks != filepath.Join(home, ".grok", "hooks", "hookyard.json") {
		t.Errorf("GrokHooks = %q", p.GrokHooks)
	}
}

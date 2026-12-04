package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/render"
	"github.com/noamsto/hookyard/internal/vocab"
)

// The expected value is the directory name Cursor actually created for the
// probe run that produced docs/design/fixtures/hook-payloads.
func TestCursorProjectSlugMatchesCursorsOwnNaming(t *testing.T) {
	dir := "/tmp/claude-1000/-home-noams-Data-git--worktrees-noamsto-hookyard-feat-1-design-spec-hookyard-as-a-standalone-cro/33cb05fe-2fe0-4094-841d-3c21fcc2dc5c/scratchpad/capture/cursor-probe"
	want := "tmp-claude-1000-home-noams-Data-git-worktrees-noamsto-hookyard-feat-1-design-spec-hookyard-as-a-standalone-cro-33cb05fe-2fe0-4094-841d-3c21fcc2dc5c-scratchpad-capture-cursor-probe"
	if got := cursorProjectSlug(dir); got != want {
		t.Errorf("slug mismatch\nwant %s\ngot  %s", want, got)
	}
}

func TestCursorWorkspaceTrustFailureHasExactFix(t *testing.T) {
	// LookPath must find cursor-agent for the trust check to reach its Fail
	// arm, so point PATH at a stub rather than whatever the host has.
	stub := filepath.Join(t.TempDir(), "cursor-agent")
	if err := os.WriteFile(stub, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(stub))

	root := t.TempDir()
	dir := filepath.Join(root, "project")
	marker := filepath.Join(root, "projects", cursorProjectSlug(dir), ".workspace-trusted")
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatal(err)
	}
	// Use a different workspace marker so the target remains untrusted.
	if err := os.MkdirAll(filepath.Join(root, "projects", "other"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "projects", "other", ".workspace-trusted"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	findings := cursorFindings(Paths{
		CursorHome: root,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  filepath.Join(root, "grok-hooks.json"),
	}, dir, "")
	trust := findings[0]
	if trust.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", trust.Status, trust.Detail)
	}
	if trust.Fix != "Open the target workspace in Cursor and accept its workspace-trust prompt." {
		t.Errorf("fix = %q, want exact Cursor trust repair", trust.Fix)
	}
}

func TestCodexWorkspaceTrustUnknownWhenAbsentFromPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	root := t.TempDir()
	dir := filepath.Join(root, "project")
	codexHome := filepath.Join(root, "codex")
	writeFile(t, filepath.Join(codexHome, "config.toml"), []byte(
		"[projects.\""+dir+"\"]\ntrust_level = \"untrusted\"\n"))

	f := findByCheck(t, codexFindings(Paths{
		CodexHome: codexHome,
		AgyHooks:  filepath.Join(root, "agy-hooks.json"),
		GrokHooks: filepath.Join(root, "grok-hooks.json"),
	}, dir), "workspace trust")
	if f.Status != Unknown {
		t.Fatalf("status = %v, want Unknown; detail=%q", f.Status, f.Detail)
	}
	if f.Engine != vocab.Codex {
		t.Errorf("engine = %v, want Codex", f.Engine)
	}
	if !strings.Contains(f.Detail, "PATH") {
		t.Errorf("detail = %q, want it to say codex is not on PATH", f.Detail)
	}
}

func TestCursorWorkspaceTrustUnknownWhenAbsentFromPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	root := t.TempDir()
	dir := filepath.Join(root, "project")

	trust := cursorFindings(Paths{
		CursorHome: root,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  filepath.Join(root, "grok-hooks.json"),
	}, dir, "")[0]
	if trust.Status != Unknown {
		t.Fatalf("status = %v, want Unknown; detail=%q", trust.Status, trust.Detail)
	}
	if trust.Engine != vocab.Cursor {
		t.Errorf("engine = %v, want Cursor", trust.Engine)
	}
	if !strings.Contains(trust.Detail, "PATH") {
		t.Errorf("detail = %q, want it to say cursor-agent is not on PATH", trust.Detail)
	}
}

// stubVersion puts name on PATH as a script whose --version output is line.
func stubVersion(t *testing.T, versions map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, line := range versions {
		if strings.Contains(line, "'") {
			t.Fatalf("version line must not contain a quote: %q", line)
		}
		body := "#!/bin/sh\nprintf '%s\\n' '" + line + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func markedCursorHooks(t *testing.T, root string) (string, string) {
	t.Helper()
	router := writeRouterBinary(t, root, true)
	cursorHome := filepath.Join(root, "cursor")
	hooks := filepath.Join(cursorHome, "hooks.json")
	if err := render.WriteCursor(hooks, []render.Entry{{
		Event:   "preToolUse",
		Matcher: "Shell",
		Command: routedCommand(router, vocab.Cursor, filepath.Join(root, "state")),
	}}); err != nil {
		t.Fatal(err)
	}
	return cursorHome, router
}

func TestCursorRegistrationFailsWhenGrokVersionLacksTheMarker(t *testing.T) {
	stubVersion(t, map[string]string{"cursor-agent": "grok 2.0.9"})
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)
	grok := filepath.Join(root, "grok-hooks.json")

	reg := findByCheck(t, cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, ""), "hookyard registered")
	if reg.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", reg.Status, reg.Detail)
	}
	if !strings.Contains(reg.Detail, grok) {
		t.Errorf("detail = %q, want the grok hooks file named", reg.Detail)
	}
	if reg.Fix != "Run hookyard install." {
		t.Errorf("fix = %q, want hookyard install", reg.Fix)
	}
}

func TestCursorRegistrationUsesGrokWhenCursorAgentIsAbsent(t *testing.T) {
	stubVersion(t, map[string]string{"grok": "grok 2.0.9"})
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)
	grok := filepath.Join(root, "missing-grok-hooks.json")

	reg := findByCheck(t, cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, ""), "hookyard registered")
	if reg.Status != Fail {
		t.Fatalf("status = %v, want Fail; detail=%q", reg.Status, reg.Detail)
	}
	if !strings.Contains(reg.Detail, grok) {
		t.Errorf("detail = %q, want the grok hooks file named", reg.Detail)
	}
}

func TestCursorRegistrationIgnoresGrokFileWhenVersionDoesNotStartWithGrok(t *testing.T) {
	stubVersion(t, map[string]string{"cursor-agent": "cursor-agent 2026.01.01"})
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)
	// A directory makes ReadFile fail. Opening it would fail the registration
	// check, so a Pass means the grok file was not consulted.
	grok := filepath.Join(root, "grok-dir")
	if err := os.Mkdir(grok, 0o700); err != nil {
		t.Fatal(err)
	}

	reg := findByCheck(t, cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, ""), "hookyard registered")
	if reg.Status != Pass {
		t.Fatalf("status = %v, want Pass; detail=%q", reg.Status, reg.Detail)
	}
	if strings.Contains(reg.Detail, grok) {
		t.Errorf("detail = %q, names the grok file a non-grok version must not read", reg.Detail)
	}
}

func TestCursorRegistrationPrefersCursorAgentVersionOverGrok(t *testing.T) {
	stubVersion(t, map[string]string{
		"cursor-agent": "cursor-agent 2026.01.01",
		"grok":         "grok 2.0.9",
	})
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)
	grok := filepath.Join(root, "grok-dir")
	if err := os.Mkdir(grok, 0o700); err != nil {
		t.Fatal(err)
	}

	reg := findByCheck(t, cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, ""), "hookyard registered")
	if reg.Status != Pass {
		t.Fatalf("status = %v, want Pass; detail=%q", reg.Status, reg.Detail)
	}
}

func TestCursorRegistrationDoesNotReadGrokFileWhenBinaryIsAbsent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)
	grok := filepath.Join(root, "grok-dir")
	if err := os.Mkdir(grok, 0o700); err != nil {
		t.Fatal(err)
	}

	findings := cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, "")
	if findings[0].Status != Unknown {
		t.Fatalf("trust status = %v, want Unknown; detail=%q", findings[0].Status, findings[0].Detail)
	}
	reg := findByCheck(t, findings, "hookyard registered")
	if reg.Status != Pass {
		t.Fatalf("status = %v, want Pass; detail=%q", reg.Status, reg.Detail)
	}
	if strings.Contains(reg.Detail, grok) {
		t.Errorf("detail = %q, names the grok file an absent binary must not read", reg.Detail)
	}
}

func TestCursorRegistrationPassesWhenGrokVersionHasTheMarker(t *testing.T) {
	stubVersion(t, map[string]string{"cursor-agent": "grok 2.0.9"})
	root := t.TempDir()
	cursorHome, router := markedCursorHooks(t, root)
	grok := filepath.Join(root, "grok", "hookyard.json")
	if err := render.WriteGrok(grok, []render.Entry{{
		Event:   "preToolUse",
		Matcher: "Shell",
		Command: routedCommand(router, vocab.Cursor, filepath.Join(root, "state")),
	}}); err != nil {
		t.Fatal(err)
	}

	reg := findByCheck(t, cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, ""), "hookyard registered")
	if reg.Status != Pass {
		t.Fatalf("status = %v, want Pass; detail=%q", reg.Status, reg.Detail)
	}
}

func TestCursorRegistrationPassesOnGrokFileWhenLegacyHooksAreMissing(t *testing.T) {
	stubVersion(t, map[string]string{"cursor-agent": "grok 2.0.9"})
	root := t.TempDir()
	router := writeRouterBinary(t, root, true)
	cursorHome := filepath.Join(root, "cursor")
	if err := os.MkdirAll(cursorHome, 0o700); err != nil {
		t.Fatal(err)
	}
	grok := filepath.Join(root, "grok", "hookyard.json")
	if err := render.WriteGrok(grok, []render.Entry{{
		Event:   "preToolUse",
		Matcher: "Shell",
		Command: routedCommand(router, vocab.Cursor, filepath.Join(root, "state")),
	}}); err != nil {
		t.Fatal(err)
	}

	findings := cursorFindings(Paths{
		CursorHome: cursorHome,
		AgyHooks:   filepath.Join(root, "agy-hooks.json"),
		GrokHooks:  grok,
	}, root, "")
	reg := findByCheck(t, findings, "hookyard registered")
	if reg.Status != Pass {
		t.Fatalf("registration = %v, want Pass; detail=%q", reg.Status, reg.Detail)
	}
	if !strings.Contains(reg.Detail, grok) {
		t.Errorf("detail = %q, want the grok hooks file named", reg.Detail)
	}
	legacy := filepath.Join(cursorHome, "hooks.json")
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy hooks file = %v, want it missing", err)
	}
	if strings.Contains(reg.Detail, legacy) {
		t.Errorf("detail = %q, names the missing legacy file", reg.Detail)
	}
	rp := findByCheck(t, findings, "router path")
	if rp.Status != Pass {
		t.Fatalf("router path = %v, want Pass; detail=%q", rp.Status, rp.Detail)
	}
	if strings.Contains(rp.Detail, legacy) {
		t.Errorf("router path detail = %q, names the missing legacy file", rp.Detail)
	}
}

func TestCursorRouterPathFailsOnGrokCommandWhenLegacyHooksAreValid(t *testing.T) {
	stubVersion(t, map[string]string{"cursor-agent": "grok 2.0.9"})
	root := t.TempDir()
	cursorHome, _ := markedCursorHooks(t, root)

	for _, tc := range []struct {
		name    string
		missing bool
	}{
		{name: "missing", missing: true},
		{name: "not-executable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var router string
			if tc.missing {
				router = filepath.Join(root, tc.name, "bin", "hookyard")
			} else {
				router = writeRouterBinary(t, filepath.Join(root, tc.name), false)
			}
			grok := filepath.Join(root, tc.name, "hookyard.json")
			if err := render.WriteGrok(grok, []render.Entry{{
				Event:   "preToolUse",
				Matcher: "Shell",
				Command: routedCommand(router, vocab.Cursor, filepath.Join(root, "state")),
			}}); err != nil {
				t.Fatal(err)
			}
			findings := cursorFindings(Paths{
				CursorHome: cursorHome,
				AgyHooks:   filepath.Join(root, "agy-hooks.json"),
				GrokHooks:  grok,
			}, root, "")
			rp := findByCheck(t, findings, "router path")
			if rp.Status != Fail {
				t.Fatalf("router path = %v, want Fail; detail=%q", rp.Status, rp.Detail)
			}
			if !strings.Contains(rp.Detail, router) {
				t.Errorf("detail = %q, want the grok command %q", rp.Detail, router)
			}
		})
	}
}

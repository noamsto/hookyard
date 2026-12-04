package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/build"
	"github.com/noamsto/hookyard/internal/manifest"
	"github.com/noamsto/hookyard/internal/record"
	"github.com/noamsto/hookyard/internal/verdict"
	"github.com/noamsto/hookyard/internal/vocab"
)

const routeFireReason = "hookyard probe deny"

// routeFireHandlerBody is the handler script body. It exits 0: printf of a
// literal cannot fail, and exit 0 is what the router classifies.
const routeFireHandlerBody = "#!/bin/sh\n" +
	"printf '%s' '{\"hookSpecificOutput\":{\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"" + routeFireReason + "\"}}'\n" +
	"exit 0\n"

// TestRouteFire runs one deny handler through the built router on each
// pre_tool path: agy yard, Grok yard (cursor, native PreToolUse), and an agy
// built plugin. Stdout is whatever verdict.Render emits for that engine.
// agy pre_tool deny renders nothing and is unenforced; the record is what
// shows the handler ran.
func TestRouteFire(t *testing.T) {
	bin := buildRouteBinary(t)

	t.Run("agy yard", func(t *testing.T) {
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "state")
		writeTable(t, stateDir, routeFireYardHandler(t, dir, "agy"))

		stdout, code := runRouteBinary(t, bin, routeFireIsolatedEnv(t, stateDir),
			readFixture(t, "agy-PreToolUse.json"),
			routeArgs("agy", vocab.PreTool, stateDir)...)
		assertRouteFire(t, vocab.Agy, stateDir, stdout, code)
	})

	t.Run("grok yard", func(t *testing.T) {
		dir := t.TempDir()
		stateDir := filepath.Join(dir, "state")
		writeTable(t, stateDir, routeFireYardHandler(t, dir, "cursor"))

		// Grok yard is the cursor engine. The fixture's native event is
		// PreToolUse; --event stays the canonical pre_tool the yard command
		// registers.
		stdout, code := runRouteBinary(t, bin, routeFireIsolatedEnv(t, stateDir),
			readFixture(t, "grok-PreToolUse.json"),
			routeArgs("cursor", vocab.PreTool, stateDir)...)
		assertRouteFire(t, vocab.Cursor, stateDir, stdout, code)
	})

	t.Run("agy plugin", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "plugin root")
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatalf("mkdir plugin root: %v", err)
		}
		writeBuildFile(t, filepath.Join(out, "handlers", "deny"), routeFireHandlerBody, 0o755)
		manifestPath := filepath.Join(t.TempDir(), "hookyard.json")
		writeBuildFile(t, manifestPath, routeFireAgyManifest, 0o644)

		if err := build.Build(vocab.Agy, build.Options{
			Manifests: []string{manifestPath},
			Out:       out,
			Name:      "hookyard-probe",
			Binary:    bin,
		}); err != nil {
			t.Fatalf("build agy plugin: %v", err)
		}
		warmPluginExecutables(t, out)

		command := agyPluginPreToolCommand(t, filepath.Join(out, "hooks.json"))
		stdout, code, stateDir := runAgyPluginCommand(t, out, command, readFixture(t, "agy-PreToolUse.json"))
		assertRouteFire(t, vocab.Agy, stateDir, stdout, code)
	})
}

const routeFireAgyManifest = `{"handlers":[{"id":"deny","exec":"handlers/deny","events":["pre_tool"],"engines":["agy"],"match":[]}]}`

func routeFireYardHandler(t *testing.T, dir, engine string) manifest.Handler {
	t.Helper()
	path := filepath.Join(dir, "deny")
	if err := os.WriteFile(path, []byte(routeFireHandlerBody), 0o700); err != nil {
		t.Fatalf("write handler: %v", err)
	}
	return manifest.Handler{
		ID:      "deny",
		Exec:    path,
		Events:  []string{vocab.PreTool},
		Engines: []string{engine},
		Match:   []string{},
	}
}

// routeFireIsolatedEnv replaces the process environment. Yard mode writes the
// record to --state-dir; HOOKYARD_STATE_DIR and HOME are the same temp dirs so
// a missed flag cannot fall back to the real home.
func routeFireIsolatedEnv(t *testing.T, stateDir string) []string {
	t.Helper()
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"HOOKYARD_STATE_DIR=" + stateDir,
	}
}

// runAgyPluginCommand runs the command copied out of hooks.json. Dir is the
// plugin root so ./bin/hookyard resolves, and PLUGIN_ROOT is that absolute
// path so the shell expands --plugin-root. runBuiltCommand cannot do this:
// it sets Dir to a decoy cwd and exports only CLAUDE_PLUGIN_ROOT.
//
// HOOKYARD_STATE_DIR is a temp dir that already exists, and HOME is another,
// so build mode's record append cannot land in the user's state dir.
func runAgyPluginCommand(t *testing.T, out, command, stdin string) (stdout string, exitCode int, stateDir string) {
	t.Helper()
	abs, err := filepath.Abs(out)
	if err != nil {
		t.Fatalf("plugin root: %v", err)
	}
	stateDir = t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), e2eBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = abs
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"PLUGIN_ROOT=" + abs,
		"HOOKYARD_STATE_DIR=" + stateDir,
		"HOME=" + t.TempDir(),
	}
	cmd.Stdin = strings.NewReader(stdin)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err = cmd.Run()
	if err == nil {
		return stdoutBuf.String(), 0, stateDir
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run plugin command %q: %v (stderr: %s)", command, err, stderrBuf.String())
	}
	return stdoutBuf.String(), exitErr.ExitCode(), stateDir
}

func agyPluginPreToolCommand(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read hooks.json: %v", err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse hooks.json: %v", err)
	}
	hookyardRaw, ok := root["hookyard"]
	if !ok {
		t.Fatalf("hooks.json has no hookyard key")
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal(hookyardRaw, &events); err != nil {
		t.Fatalf("parse hookyard: %v", err)
	}
	var groups []struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(events["PreToolUse"], &groups); err != nil {
		t.Fatalf("parse PreToolUse: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command == "" {
		t.Fatalf("want one PreToolUse command, got %+v", groups)
	}
	return groups[0].Hooks[0].Command
}

// assertRouteFire compares stdout to verdict.Render for canonical pre_tool,
// native PreToolUse, verdict deny, and the probe reason. The router appends
// a newline only when Render's stdout is non-empty. The record must show the
// deny actually ran: agy's rendered stdout is empty either way.
func assertRouteFire(t *testing.T, engine vocab.Engine, stateDir, stdout string, code int) {
	t.Helper()
	if code != 0 {
		t.Fatalf("want exit 0, got %d", code)
	}
	rendered := verdict.Render(verdict.Input{
		Engine:         engine,
		CanonicalEvent: vocab.PreTool,
		NativeEvent:    "PreToolUse",
		Verdict:        verdict.Deny,
		Reason:         routeFireReason,
	})
	want := ""
	if len(rendered.Stdout) > 0 {
		want = string(rendered.Stdout) + "\n"
	}
	if stdout != want {
		t.Errorf("stdout = %q, want Render %q", stdout, want)
	}

	rec := readRecord(t, stateDir)
	if rec.Router != record.RouterOK {
		t.Fatalf("router = %q, want %q (reason %q)", rec.Router, record.RouterOK, rec.Reason)
	}
	if rec.Verdict != record.OutcomeDeny {
		t.Errorf("verdict = %q, want %q", rec.Verdict, record.OutcomeDeny)
	}
	if rec.Reason != routeFireReason {
		t.Errorf("reason = %q, want %q", rec.Reason, routeFireReason)
	}
	if rec.Enforced != rendered.Enforced {
		t.Errorf("enforced = %v, want Render's %v", rec.Enforced, rendered.Enforced)
	}
	if rec.Engine != string(engine) {
		t.Errorf("engine = %q, want %q", rec.Engine, engine)
	}
	if rec.CanonicalEvent != vocab.PreTool || rec.NativeEvent != "PreToolUse" {
		t.Errorf("event = %s/%s, want %s/PreToolUse", rec.CanonicalEvent, rec.NativeEvent, vocab.PreTool)
	}
	if len(rec.Handlers) != 1 || rec.Handlers[0].Outcome != record.OutcomeDeny {
		t.Errorf("handlers = %+v, want one deny", rec.Handlers)
	}
}

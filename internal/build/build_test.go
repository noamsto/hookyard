package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/internal/manifest"
	"github.com/noamsto/hookyard/internal/vocab"
)

var update = flag.Bool("update", false, "rewrite golden files")

const manifestBody = `{"handlers":[
  {"id":"deny","exec":"handlers/deny.sh","events":["pre_tool"],"engines":["claude-code","codex"],"match":["Bash"]},
  {"id":"log","exec":"handlers/log.sh","events":["post_tool"],"engines":["claude-code"],"lane":"fire_and_forget"}
]}`

func writeFile(t *testing.T, path string, content []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, mode); err != nil {
		t.Fatal(err)
	}
}

// setupPlugin lays out a plugin root with the manifest's two handler scripts,
// a manifest file naming them plugin-root-relative, and a fake binary to
// bundle. The manifest lives outside root, matching how an author invokes
// build against their own tree.
func setupPlugin(t *testing.T) (root, manifestPath, binaryPath string) {
	t.Helper()
	root = t.TempDir()
	writeFile(t, filepath.Join(root, "handlers", "deny.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "handlers", "log.sh"), []byte("#!/bin/sh\n"), 0o755)

	manifestPath = filepath.Join(t.TempDir(), "hookyard.json")
	writeFile(t, manifestPath, []byte(manifestBody), 0o644)

	binaryPath = filepath.Join(t.TempDir(), "fake-hookyard")
	writeFile(t, binaryPath, []byte("fake-binary"), 0o755)
	return root, manifestPath, binaryPath
}

func tablePath(root string) string { return filepath.Join(root, manifest.PluginTablePath) }

func TestBuildGolden(t *testing.T) {
	root, manifestPath, binaryPath := setupPlugin(t)

	if err := Build(vocab.ClaudeCode, Options{
		Manifests: []string{manifestPath},
		Out:       root,
		Name:      "example",
		Binary:    binaryPath,
	}); err != nil {
		t.Fatal(err)
	}

	generated := map[string]string{
		"hooks/hooks.json":           filepath.Join(root, "hooks", "hooks.json"),
		"hookyard/table.json":        filepath.Join(root, "hookyard", "table.json"),
		".claude-plugin/plugin.json": filepath.Join(root, ".claude-plugin", "plugin.json"),
		"bin/hookyard":               filepath.Join(root, "bin", "hookyard"),
	}
	for rel, path := range generated {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		golden := filepath.Join("testdata", "golden", filepath.FromSlash(rel))
		if *update {
			writeFile(t, golden, got, 0o644)
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%s: reading golden: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s mismatch\ngot:\n%s\nwant:\n%s", rel, got, want)
		}
	}

	modes := map[string]os.FileMode{
		filepath.Join(root, "hooks", "hooks.json"):                                              0o644,
		filepath.Join(root, "hookyard", "table.json"):                                           0o644,
		filepath.Join(root, ".claude-plugin", "plugin.json"):                                    0o644,
		filepath.Join(root, "bin", "hookyard"):                                                  0o755,
		filepath.Join(root, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH)): 0o755,
	}
	for path, want := range modes {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}

	binPath := filepath.Join(root, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH))
	gotBinary, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBinary) != "fake-binary" {
		t.Errorf("bundled binary = %q, want %q", gotBinary, "fake-binary")
	}
}

func TestBuildKeepsAnExistingPluginJSON(t *testing.T) {
	root, manifestPath, binaryPath := setupPlugin(t)
	pluginJSONPath := filepath.Join(root, ".claude-plugin", "plugin.json")
	existing := []byte(`{"name":"mine","description":"x"}`)
	writeFile(t, pluginJSONPath, existing, 0o644)

	if err := Build(vocab.ClaudeCode, Options{
		Manifests: []string{manifestPath},
		Out:       root,
		Binary:    binaryPath,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(pluginJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, existing) {
		t.Errorf("plugin.json changed: got %s, want %s", got, existing)
	}
}

func TestBuildMergesHooksJSONAndIsIdempotent(t *testing.T) {
	root, manifestPath, binaryPath := setupPlugin(t)
	hooksPath := filepath.Join(root, "hooks", "hooks.json")
	foreign := `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"/usr/bin/true","timeout":5}]}]}}`
	writeFile(t, hooksPath, []byte(foreign), 0o644)

	opts := Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath}
	if err := Build(vocab.ClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "/usr/bin/true") {
		t.Fatalf("foreign hook was stripped: %s", first)
	}

	if err := Build(vocab.ClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("rebuild is not idempotent\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestBuildErrors(t *testing.T) {
	t.Run("unsupported engine", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPlugin(t)
		err := Build(vocab.Codex, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})

	t.Run("missing handler file", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPlugin(t)
		if err := os.Remove(filepath.Join(root, "handlers", "deny.sh")); err != nil {
			t.Fatal(err)
		}
		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})

	t.Run("absolute exec in manifest", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "handlers", "deny.sh"), []byte("#!/bin/sh\n"), 0o755)
		manifestPath := filepath.Join(t.TempDir(), "hookyard.json")
		body := fmt.Sprintf(`{"handlers":[{"id":"deny","exec":%q,"events":["pre_tool"],"engines":["claude-code"],"match":["Bash"]}]}`,
			filepath.Join(root, "handlers", "deny.sh"))
		writeFile(t, manifestPath, []byte(body), 0o644)
		binaryPath := filepath.Join(t.TempDir(), "fake-hookyard")
		writeFile(t, binaryPath, []byte("fake-binary"), 0o755)

		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "must be relative to the plugin root") {
			t.Errorf("got %v, want an error about the plugin-root-relative exec form", err)
		}
	})

	t.Run("plugin.json absent and name empty", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPlugin(t)
		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "--name is required") {
			t.Errorf("got %v, want an error about --name", err)
		}
	})

	t.Run("hooks.json is a symlink", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPlugin(t)
		hooksPath := filepath.Join(root, "hooks", "hooks.json")
		if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "elsewhere.json")
		writeFile(t, target, []byte(`{}`), 0o644)
		if err := os.Symlink(target, hooksPath); err != nil {
			t.Fatal(err)
		}
		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})

	for _, dir := range []string{"bin", "hooks", "hookyard", ".claude-plugin"} {
		t.Run(dir+" is a symlink", func(t *testing.T) {
			root, manifestPath, binaryPath := setupPlugin(t)
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(root, dir)); err != nil {
				t.Fatal(err)
			}
			err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
			requireErrorAndNothingWritten(t, root, err)
			if !strings.Contains(err.Error(), outside) || !strings.Contains(err.Error(), "--out") {
				t.Errorf("got %v, want an error naming --out and the link target %s", err, outside)
			}
			entries, readErr := os.ReadDir(outside)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 0 {
				t.Errorf("build wrote %d entries through the %s link into %s", len(entries), dir, outside)
			}
		})
	}

	t.Run("malformed existing hooks.json", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPlugin(t)
		writeFile(t, filepath.Join(root, "hooks", "hooks.json"), []byte("not json"), 0o644)
		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})
}

const piManifestBody = `{"handlers":[
  {"id":"guard","exec":"handlers/guard.sh","events":["pre_tool"],"engines":["pi"],"match":["Bash"]},
  {"id":"log","exec":"handlers/log.sh","events":["post_tool"],"engines":["pi"],"lane":"fire_and_forget"}
],
"commands":[
  {"name":"aeye","description":"Open the aeye image carousel for this session","exec":"scripts/aeye-toggle"}
]}`

// setupPiPlugin is setupPlugin's pi counterpart: the two handler scripts plus
// the one command exec the manifest names, all plugin-root-relative.
func setupPiPlugin(t *testing.T) (root, manifestPath, binaryPath string) {
	t.Helper()
	root = t.TempDir()
	writeFile(t, filepath.Join(root, "handlers", "guard.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "handlers", "log.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "scripts", "aeye-toggle"), []byte("#!/bin/sh\n"), 0o755)

	manifestPath = filepath.Join(t.TempDir(), "hookyard.json")
	writeFile(t, manifestPath, []byte(piManifestBody), 0o644)

	binaryPath = filepath.Join(t.TempDir(), "fake-hookyard")
	writeFile(t, binaryPath, []byte("fake-binary"), 0o755)
	return root, manifestPath, binaryPath
}

func TestPiBuildGolden(t *testing.T) {
	root, manifestPath, binaryPath := setupPiPlugin(t)

	if err := Build(vocab.Pi, Options{
		Manifests: []string{manifestPath},
		Out:       root,
		Name:      "example",
		Binary:    binaryPath,
	}); err != nil {
		t.Fatal(err)
	}

	generated := map[string]string{
		"package.json":           filepath.Join(root, "package.json"),
		"extensions/hookyard.ts": filepath.Join(root, "extensions", "hookyard.ts"),
		"hookyard/table.json":    filepath.Join(root, "hookyard", "table.json"),
		"bin/hookyard":           filepath.Join(root, "bin", "hookyard"),
	}
	for rel, path := range generated {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		golden := filepath.Join("testdata", "golden-pi", filepath.FromSlash(rel))
		if *update {
			writeFile(t, golden, got, 0o644)
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%s: reading golden: %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s mismatch\ngot:\n%s\nwant:\n%s", rel, got, want)
		}
	}

	modes := map[string]os.FileMode{
		filepath.Join(root, "package.json"):                                                     0o644,
		filepath.Join(root, "extensions", "hookyard.ts"):                                        0o644,
		filepath.Join(root, "hookyard", "table.json"):                                           0o644,
		filepath.Join(root, "bin", "hookyard"):                                                  0o755,
		filepath.Join(root, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH)): 0o755,
	}
	for path, want := range modes {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}

	binPath := filepath.Join(root, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH))
	gotBinary, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBinary) != "fake-binary" {
		t.Errorf("bundled binary = %q, want %q", gotBinary, "fake-binary")
	}
}

// TestPiBuildGolden's fixture passes exactly one manifest contributing
// exactly one command, so `commands = append(commands, m.Commands...)` and a
// plain last-manifest-wins overwrite render byte-identical output there. This
// test uses two manifests, each contributing its own command, so a
// regression that drops every manifest's commands but the last would leave
// the rendered bridge missing one.
func TestPiBuildAggregatesCommandsFromEveryManifest(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "handlers", "guard1.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "handlers", "guard2.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "scripts", "one.sh"), []byte("#!/bin/sh\n"), 0o755)
	writeFile(t, filepath.Join(root, "scripts", "two.sh"), []byte("#!/bin/sh\n"), 0o755)

	manifestOnePath := filepath.Join(t.TempDir(), "one.json")
	writeFile(t, manifestOnePath, []byte(`{"handlers":[`+
		`{"id":"guard-one","exec":"handlers/guard1.sh","events":["pre_tool"],"engines":["pi"],"match":["Bash"]}],`+
		`"commands":[{"name":"cmd-one","description":"first command","exec":"scripts/one.sh"}]}`), 0o644)

	manifestTwoPath := filepath.Join(t.TempDir(), "two.json")
	writeFile(t, manifestTwoPath, []byte(`{"handlers":[`+
		`{"id":"guard-two","exec":"handlers/guard2.sh","events":["pre_tool"],"engines":["pi"],"match":["Bash"]}],`+
		`"commands":[{"name":"cmd-two","description":"second command","exec":"scripts/two.sh"}]}`), 0o644)

	binaryPath := filepath.Join(t.TempDir(), "fake-hookyard")
	writeFile(t, binaryPath, []byte("fake-binary"), 0o755)

	if err := Build(vocab.Pi, Options{
		Manifests: []string{manifestOnePath, manifestTwoPath},
		Out:       root,
		Name:      "example",
		Binary:    binaryPath,
	}); err != nil {
		t.Fatal(err)
	}

	rendered, err := os.ReadFile(filepath.Join(root, "extensions", "hookyard.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"cmd-one"`, `"name":"cmd-two"`} {
		if !strings.Contains(string(rendered), want) {
			t.Errorf("extensions/hookyard.ts does not contain %s: only one manifest's commands survived aggregation\n%s", want, rendered)
		}
	}
}

func TestPiBuildMergesPackageJSONAndIsIdempotent(t *testing.T) {
	root, manifestPath, binaryPath := setupPiPlugin(t)
	packageJSONPath := filepath.Join(root, "package.json")
	existing := []byte(`{"name":"mine","version":"1.0.0","pi":{"extensions":["./other.ts"],"settings":{"x":1}}}`)
	writeFile(t, packageJSONPath, existing, 0o644)

	opts := Options{Manifests: []string{manifestPath}, Out: root, Binary: binaryPath}
	if err := Build(vocab.Pi, opts); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(packageJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(first, &doc); err != nil {
		t.Fatalf("package.json is not valid JSON: %v\n%s", err, first)
	}
	if doc["name"] != "mine" || doc["version"] != "1.0.0" {
		t.Errorf("existing top-level keys were not kept: %s", first)
	}
	pi, _ := doc["pi"].(map[string]any)
	if pi == nil {
		t.Fatalf(`"pi" key missing or not an object: %s`, first)
	}
	if _, ok := pi["settings"]; !ok {
		t.Errorf(`existing "pi.settings" key was not kept: %s`, first)
	}
	extensions, _ := pi["extensions"].([]any)
	want := []any{"./other.ts", "./extensions/hookyard.ts"}
	if len(extensions) != len(want) || extensions[0] != want[0] || extensions[1] != want[1] {
		t.Errorf("pi.extensions = %v, want %v", extensions, want)
	}

	if err := Build(vocab.Pi, opts); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(packageJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Errorf("rebuild is not idempotent\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

// TestPiBuildMergePackageJSONKeepsKeyOrder pins the failure mode a
// map[string]json.RawMessage merge would reintroduce: alphabetically
// re-sorting a hand-maintained package.json's top-level and pi.* keys turns a
// two-line hook change into a whole-file diff for the plugin author.
func TestPiBuildMergePackageJSONKeepsKeyOrder(t *testing.T) {
	existing := []byte(`{"scripts":{},"name":"mine","pi":{"settings":{"x":1},"extensions":["./other.ts"]},"version":"1.0.0"}`)
	got, err := mergePackageJSON("package.json", existing, "")
	if err != nil {
		t.Fatal(err)
	}

	positions := func(s string, keys ...string) []int {
		out := make([]int, len(keys))
		for i, key := range keys {
			out[i] = strings.Index(s, `"`+key+`"`)
			if out[i] < 0 {
				t.Fatalf("key %q missing from output: %s", key, s)
			}
		}
		return out
	}

	top := positions(string(got), "scripts", "name", "pi", "version")
	if !slices.IsSorted(top) {
		t.Errorf("top-level key order not preserved: %s", got)
	}
	nested := positions(string(got), "settings", "extensions")
	if !slices.IsSorted(nested) {
		t.Errorf("pi.* key order not preserved: %s", got)
	}
}

func TestPiBuildErrors(t *testing.T) {
	t.Run("missing handler file", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPiPlugin(t)
		if err := os.Remove(filepath.Join(root, "handlers", "guard.sh")); err != nil {
			t.Fatal(err)
		}
		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})

	t.Run("missing command exec", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPiPlugin(t)
		if err := os.Remove(filepath.Join(root, "scripts", "aeye-toggle")); err != nil {
			t.Fatal(err)
		}
		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), `command "aeye"`) {
			t.Errorf("got %v, want an error naming the command", err)
		}
	})

	t.Run("absolute exec in manifest", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "handlers", "guard.sh"), []byte("#!/bin/sh\n"), 0o755)
		manifestPath := filepath.Join(t.TempDir(), "hookyard.json")
		body := fmt.Sprintf(`{"handlers":[{"id":"guard","exec":%q,"events":["pre_tool"],"engines":["pi"],"match":["Bash"]}]}`,
			filepath.Join(root, "handlers", "guard.sh"))
		writeFile(t, manifestPath, []byte(body), 0o644)
		binaryPath := filepath.Join(t.TempDir(), "fake-hookyard")
		writeFile(t, binaryPath, []byte("fake-binary"), 0o755)

		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "must be relative to the plugin root") {
			t.Errorf("got %v, want an error about the plugin-root-relative exec form", err)
		}
	})

	t.Run("package.json absent and name empty", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPiPlugin(t)
		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "--name is required") {
			t.Errorf("got %v, want an error about --name", err)
		}
	})

	t.Run("malformed existing package.json", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPiPlugin(t)
		writeFile(t, filepath.Join(root, "package.json"), []byte("not json"), 0o644)
		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "not valid JSON") {
			t.Errorf("got %v, want an error about invalid JSON", err)
		}
	})

	for name, content := range map[string][]byte{
		"empty existing package.json":           {},
		"whitespace-only existing package.json": []byte("  \n\t "),
	} {
		t.Run(name, func(t *testing.T) {
			root, manifestPath, binaryPath := setupPiPlugin(t)
			writeFile(t, filepath.Join(root, "package.json"), content, 0o644)
			err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
			requireErrorAndNothingWritten(t, root, err)
			if !strings.Contains(err.Error(), "empty") {
				t.Errorf("got %v, want an error about the empty file", err)
			}
		})
	}

	t.Run("commands refused for claude-code", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "handlers", "guard.sh"), []byte("#!/bin/sh\n"), 0o755)
		writeFile(t, filepath.Join(root, "scripts", "aeye-toggle"), []byte("#!/bin/sh\n"), 0o755)
		manifestPath := filepath.Join(t.TempDir(), "hookyard.json")
		body := `{"handlers":[{"id":"guard","exec":"handlers/guard.sh","events":["pre_tool"],"engines":["claude-code"],"match":["Bash"]}],
"commands":[{"name":"aeye","description":"Open the aeye image carousel","exec":"scripts/aeye-toggle"}]}`
		writeFile(t, manifestPath, []byte(body), 0o644)
		binaryPath := filepath.Join(t.TempDir(), "fake-hookyard")
		writeFile(t, binaryPath, []byte("fake-binary"), 0o755)

		err := Build(vocab.ClaudeCode, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "commands are supported only for pi") {
			t.Errorf("got %v, want an error naming pi as the only engine commands are supported for", err)
		}
	})

	t.Run("no handler claims pi", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "handlers", "guard.sh"), []byte("#!/bin/sh\n"), 0o755)
		manifestPath := filepath.Join(t.TempDir(), "hookyard.json")
		body := `{"handlers":[{"id":"guard","exec":"handlers/guard.sh","events":["pre_tool"],"engines":["claude-code"],"match":["Bash"]}]}`
		writeFile(t, manifestPath, []byte(body), 0o644)
		binaryPath := filepath.Join(t.TempDir(), "fake-hookyard")
		writeFile(t, binaryPath, []byte("fake-binary"), 0o755)

		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "no handler in the manifests claims pi") {
			t.Errorf("got %v, want an error about no handler claiming pi", err)
		}
	})

	for _, dir := range []string{"bin", "hookyard", "extensions"} {
		t.Run(dir+" is a symlink", func(t *testing.T) {
			root, manifestPath, binaryPath := setupPiPlugin(t)
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(root, dir)); err != nil {
				t.Fatal(err)
			}
			err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
			requireErrorAndNothingWritten(t, root, err)
			if !strings.Contains(err.Error(), outside) || !strings.Contains(err.Error(), "--out") {
				t.Errorf("got %v, want an error naming --out and the link target %s", err, outside)
			}
			entries, readErr := os.ReadDir(outside)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 0 {
				t.Errorf("build wrote %d entries through the %s link into %s", len(entries), dir, outside)
			}
		})
	}

	t.Run("package.json is a symlink", func(t *testing.T) {
		root, manifestPath, binaryPath := setupPiPlugin(t)
		packageJSONPath := filepath.Join(root, "package.json")
		target := filepath.Join(t.TempDir(), "elsewhere.json")
		writeFile(t, target, []byte(`{}`), 0o644)
		if err := os.Symlink(target, packageJSONPath); err != nil {
			t.Fatal(err)
		}
		err := Build(vocab.Pi, Options{Manifests: []string{manifestPath}, Out: root, Name: "example", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
	})
}

func requireErrorAndNothingWritten(t *testing.T, root string, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("want an error, got nil")
	}
	if _, statErr := os.Stat(tablePath(root)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("table.json exists after a failed build (stat err: %v)", statErr)
	}
}

// launcherSupported reports whether this host's GOOS/GOARCH is one the
// launcher script itself recognizes, so the "supported host" and "missing
// binary" subtests below exercise the real uname on a host they can pass on.
func launcherSupported() bool {
	switch runtime.GOOS {
	case "linux", "darwin":
	default:
		return false
	}
	switch runtime.GOARCH {
	case "amd64", "arm64":
	default:
		return false
	}
	return true
}

func TestLauncherSelectsTheBundledBinary(t *testing.T) {
	if !launcherSupported() {
		t.Skipf("launcher does not recognize %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	dir := t.TempDir()
	launcherPath := filepath.Join(dir, "bin", "hookyard")
	writeFile(t, launcherPath, launcher, 0o755)
	binPath := filepath.Join(dir, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH))
	writeFile(t, binPath, []byte("#!/bin/sh\necho \"args:$*\"; cat\n"), 0o755)

	cmd := exec.Command("sh", launcherPath, "a", "b c")
	cmd.Stdin = strings.NewReader("payload")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("launcher failed: %v", err)
	}
	if got, want := string(out), "args:a b c\npayload"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLauncherExitsCleanlyOnAnUnsupportedHost(t *testing.T) {
	dir := t.TempDir()
	launcherPath := filepath.Join(dir, "bin", "hookyard")
	writeFile(t, launcherPath, launcher, 0o755)

	fakeUnameDir := t.TempDir()
	writeFile(t, filepath.Join(fakeUnameDir, "uname"), []byte("#!/bin/sh\necho Plan9\n"), 0o755)

	cmd := exec.Command("sh", launcherPath)
	cmd.Env = append(os.Environ(), "PATH="+fakeUnameDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("launcher should exit 0 on an unsupported host: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("got stdout %q, want none", out)
	}
}

func TestLauncherExitsCleanlyWhenTheBinaryIsMissing(t *testing.T) {
	if !launcherSupported() {
		t.Skipf("launcher does not recognize %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	dir := t.TempDir()
	launcherPath := filepath.Join(dir, "bin", "hookyard")
	writeFile(t, launcherPath, launcher, 0o755)

	cmd := exec.Command("sh", launcherPath)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("launcher should exit 0 when the binary is missing: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("got stdout %q, want none", out)
	}
}

// agyDenyScript saves stdin to an absolute file under the temp dir, prints
// the deny verdict, and exits 0. The unit test does not run it; the live
// probe builds the same manifest.
func agyDenyScript(capture string) string {
	return fmt.Sprintf(`#!/bin/sh
cat > %q
printf '%%s' '{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"hookyard probe deny"}}'
exit 0
`, capture)
}

const agyManifestBody = `{"handlers":[{"id":"deny","exec":"handlers/deny.sh","events":["pre_tool"],"engines":["agy"]}]}`

func setupAgyPlugin(t *testing.T) (root, manifestPath, binaryPath string) {
	t.Helper()
	root = t.TempDir()
	writeFile(t, filepath.Join(root, "handlers", "deny.sh"), []byte(agyDenyScript(filepath.Join(root, "stdin.json"))), 0o755)
	manifestPath = filepath.Join(t.TempDir(), "hookyard.json")
	writeFile(t, manifestPath, []byte(agyManifestBody), 0o644)
	binaryPath = filepath.Join(t.TempDir(), "fake-hookyard")
	writeFile(t, binaryPath, []byte("fake-binary"), 0o755)
	return root, manifestPath, binaryPath
}

func TestBuildAgy(t *testing.T) {
	t.Run("fresh out dir", func(t *testing.T) {
		root, manifestPath, binaryPath := setupAgyPlugin(t)
		if err := Build(vocab.Agy, Options{
			Manifests: []string{manifestPath},
			Out:       root,
			Name:      "hookyard-probe",
			Binary:    binaryPath,
		}); err != nil {
			t.Fatal(err)
		}

		matcher, command := agyPreToolCommand(t, filepath.Join(root, "hooks.json"))
		if matcher != "*" {
			t.Errorf("matcher = %q, want *", matcher)
		}
		const want = `./bin/hookyard route --registered-for agy --event pre_tool --plugin-root "$PLUGIN_ROOT"`
		if command != want {
			t.Errorf("command = %q, want %q", command, want)
		}
		if !strings.Contains(command, "--event pre_tool") || !strings.Contains(command, `--plugin-root "$PLUGIN_ROOT"`) {
			t.Errorf("command %q missing --event pre_tool or --plugin-root \"$PLUGIN_ROOT\"", command)
		}
		if !strings.Contains(command, "./bin/hookyard") {
			t.Errorf("command %q does not use ./bin/hookyard", command)
		}
		if strings.Contains(command, "CLAUDE_PLUGIN_ROOT") || strings.Contains(command, "${CLAUDE_PLUGIN_ROOT}") {
			t.Errorf("command %q uses CLAUDE_PLUGIN_ROOT", command)
		}

		gotPlugin, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		const wantPlugin = "{\"name\":\"hookyard-probe\"}\n"
		if string(gotPlugin) != wantPlugin {
			t.Errorf("plugin.json = %q, want %q", gotPlugin, wantPlugin)
		}
		for _, rel := range []string{
			filepath.Join(".antigravity-plugin", "plugin.json"),
			filepath.Join(".gemini-plugin", "plugin.json"),
			filepath.Join("hooks", "hooks.json"),
		} {
			if _, err := os.Lstat(filepath.Join(root, rel)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s exists or could not be statted: %v", rel, err)
			}
		}

		table, err := os.ReadFile(filepath.Join(root, manifest.PluginTablePath))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(table), `"id":"deny"`) || !strings.Contains(string(table), `"agy"`) {
			t.Errorf("table = %s", table)
		}
		binPath := filepath.Join(root, "bin", fmt.Sprintf("hookyard-%s-%s", runtime.GOOS, runtime.GOARCH))
		gotBinary, err := os.ReadFile(binPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotBinary) != "fake-binary" {
			t.Errorf("bundled binary = %q, want fake-binary", gotBinary)
		}
		info, err := os.Stat(filepath.Join(root, "bin", "hookyard"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Errorf("launcher mode = %o, want 755", info.Mode().Perm())
		}
	})

	t.Run("existing plugin.json is left untouched", func(t *testing.T) {
		root, manifestPath, binaryPath := setupAgyPlugin(t)
		existing := []byte("{\"name\":\"mine\",\"description\":\"x\"}\n")
		writeFile(t, filepath.Join(root, "plugin.json"), existing, 0o644)
		if err := Build(vocab.Agy, Options{
			Manifests: []string{manifestPath},
			Out:       root,
			Binary:    binaryPath,
		}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, existing) {
			t.Errorf("plugin.json changed: got %s, want %s", got, existing)
		}
	})

	t.Run("antigravity marker blocks a second plugin.json", func(t *testing.T) {
		root, manifestPath, binaryPath := setupAgyPlugin(t)
		marker := filepath.Join(root, ".antigravity-plugin", "plugin.json")
		existing := []byte("{\"name\":\"mine\"}\n")
		writeFile(t, marker, existing, 0o644)
		if err := Build(vocab.Agy, Options{
			Manifests: []string{manifestPath},
			Out:       root,
			Binary:    binaryPath,
		}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, existing) {
			t.Errorf("marker changed: got %s, want %s", got, existing)
		}
		if _, err := os.Lstat(filepath.Join(root, "plugin.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("plugin.json was written beside an existing marker: %v", err)
		}
	})

	t.Run("name required when no marker exists", func(t *testing.T) {
		root, manifestPath, binaryPath := setupAgyPlugin(t)
		err := Build(vocab.Agy, Options{Manifests: []string{manifestPath}, Out: root, Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "--name is required") {
			t.Errorf("got %v, want an error about --name", err)
		}
	})

	t.Run("commands are refused", func(t *testing.T) {
		root, manifestPath, binaryPath := setupAgyPlugin(t)
		body := agyManifestBody[:len(agyManifestBody)-1] +
			`,"commands":[{"name":"aeye","description":"open","exec":"scripts/aeye"}]}`
		writeFile(t, manifestPath, []byte(body), 0o644)
		writeFile(t, filepath.Join(root, "scripts", "aeye"), []byte("#!/bin/sh\n"), 0o755)
		err := Build(vocab.Agy, Options{Manifests: []string{manifestPath}, Out: root, Name: "hookyard-probe", Binary: binaryPath})
		requireErrorAndNothingWritten(t, root, err)
		if !strings.Contains(err.Error(), "commands are supported only") {
			t.Errorf("got %v, want an error refusing commands", err)
		}
	})
}

func agyPreToolCommand(t *testing.T, path string) (matcher, command string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("hooks.json: %v", err)
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal(root["hookyard"], &events); err != nil {
		t.Fatalf("hookyard: %v", err)
	}
	var groups []struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(events["PreToolUse"], &groups); err != nil {
		t.Fatalf("PreToolUse: %v", err)
	}
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		t.Fatalf("PreToolUse groups = %+v", groups)
	}
	return groups[0].Matcher, groups[0].Hooks[0].Command
}

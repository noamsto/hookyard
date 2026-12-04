package envelope

import (
	"slices"
	"testing"

	"github.com/noamsto/hookyard/internal/vocab"
)

func TestReexportedVocabMatchesInternal(t *testing.T) {
	if !slices.Equal(Engines(), vocab.Engines) {
		t.Errorf("Engines() = %v, want %v", Engines(), vocab.Engines)
	}
	if !slices.Equal(CanonicalEvents(), vocab.CanonicalEvents) {
		t.Errorf("CanonicalEvents() = %v, want %v", CanonicalEvents(), vocab.CanonicalEvents)
	}
	if ClaudeCode != vocab.ClaudeCode || Codex != vocab.Codex || Cursor != vocab.Cursor || Pi != vocab.Pi || Agy != vocab.Agy {
		t.Error("engine constants drifted from internal/vocab")
	}
	if SessionStart != vocab.SessionStart || TurnEnd != vocab.TurnEnd || PreTool != vocab.PreTool {
		t.Error("canonical event constants drifted from internal/vocab")
	}
	for _, e := range vocab.Engines {
		if !slices.Equal(ProcessNames(e), vocab.ProcessNames(e)) {
			t.Errorf("ProcessNames(%s) = %v, want %v", e, ProcessNames(e), vocab.ProcessNames(e))
		}
	}
	if got, ok := EngineForProcess("claude"); !ok || got != ClaudeCode {
		t.Errorf(`EngineForProcess("claude") = (%q, %v), want (%q, true)`, got, ok, ClaudeCode)
	}
	if got := ProcessNames(Cursor); !slices.Equal(got, []string{"cursor-agent", "grok"}) {
		t.Errorf("ProcessNames(Cursor) = %v, want [cursor-agent grok]", got)
	}
	if got := ProcessNames(Agy); !slices.Equal(got, []string{"agy"}) {
		t.Errorf("ProcessNames(Agy) = %v, want [agy]", got)
	}
}

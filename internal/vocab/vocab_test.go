package vocab

import "testing"

func TestEveryEngineHasProcessName(t *testing.T) {
	for _, e := range Engines {
		if len(ProcessNames(e)) == 0 {
			t.Errorf("ProcessNames(%s) is empty", e)
		}
	}
}

func TestEngineForProcessRoundTrips(t *testing.T) {
	for _, e := range Engines {
		for _, name := range ProcessNames(e) {
			if got, ok := EngineForProcess(name); !ok || got != e {
				t.Errorf("EngineForProcess(%q) = (%q, %v), want (%q, true)", name, got, ok, e)
			}
		}
	}
}

func TestEngineForProcessTable(t *testing.T) {
	tests := []struct {
		name string
		want Engine
		ok   bool
	}{
		{"claude", ClaudeCode, true},
		{"cursor-agent", Cursor, true},
		{"grok", Cursor, true},
		{"agy", Agy, true},
		{"node", Pi, true},
		{"bash", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		if got, ok := EngineForProcess(tt.name); got != tt.want || ok != tt.ok {
			t.Errorf("EngineForProcess(%q) = (%q, %v), want (%q, %v)", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNoProcessNameMapsToTwoEngines(t *testing.T) {
	owner := map[string]Engine{}
	for _, e := range Engines {
		for _, name := range ProcessNames(e) {
			if prev, dup := owner[name]; dup {
				t.Errorf("process name %q maps to both %s and %s", name, prev, e)
			}
			owner[name] = e
		}
	}
}

func TestProcessNamesReturnsCopy(t *testing.T) {
	names := ProcessNames(Pi)
	names[0] = "mutated"
	if got := ProcessNames(Pi)[0]; got != "pi" {
		t.Errorf("ProcessNames(Pi) shares storage with the table: first name is now %q", got)
	}
}

// D1 remaps canonical TurnEnd onto pi's settle boundary, not its per-turn
// native; NativeEvent must resolve both the canonical name and the
// engine-scoped pi:turn_end escape hatch to the right native spellings.
func TestNativeEventPiTurnEndRemap(t *testing.T) {
	if got, ok := NativeEvent(Pi, TurnEnd); !ok || got != "agent_before_settle" {
		t.Errorf("NativeEvent(Pi, TurnEnd) = (%q, %v), want (%q, true)", got, ok, "agent_before_settle")
	}
	if got, ok := NativeEvent(Pi, "pi:turn_end"); !ok || got != "turn_end" {
		t.Errorf(`NativeEvent(Pi, "pi:turn_end") = (%q, %v), want (%q, true)`, got, ok, "turn_end")
	}
}

package write

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/commit/committest"
	"github.com/noamsto/hookyard/cmd/priors/internal/fact"
	"github.com/noamsto/hookyard/cmd/priors/internal/gate"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/store"
)

const callerUID = 1234

// proposedFact is the fact a client's complete() hands the store service.
func proposedFact(name string) fact.Fact {
	return complete(request(name, personalRepo), now)
}

func marshal(t *testing.T, f fact.Fact) []byte {
	t.Helper()
	b, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func publish(t *testing.T, fx fixture, raw []byte) (Result, error) {
	t.Helper()
	return Publish(context.Background(), fx.cfg, route.StorePersonal, raw, PublishOptions{CallerUID: callerUID}, fx.deps)
}

func TestPublishRefuses(t *testing.T) {
	tests := []struct {
		name string
		edit func(t *testing.T, fx *fixture, f *fact.Fact)
		raw  []byte // used instead of the edited fact when set
		want string
	}{
		{"confidence reviewed", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Metadata.Confidence = "reviewed" }, nil, "confidence"},
		{"confidence unverified", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Metadata.Confidence = "unverified" }, nil, "confidence"},
		{"confidence missing", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Metadata.Confidence = "" }, nil, "confidence"},
		{"flags", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Metadata.Flags = []string{"provenance:external"} }, nil, "flags"},
		{"node type", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Metadata.NodeType = "skill" }, nil, "node_type"},
		{"content gate", func(_ *testing.T, _ *fixture, f *fact.Fact) {
			f.Body = "Docs live at https://example.com/docs.\n"
		}, nil, "would be flagged: content:url"},
		{"size gate", func(_ *testing.T, _ *fixture, f *fact.Fact) {
			f.Body = strings.Repeat("plain words here. ", gate.MaxFactBytes/10) + "\n"
		}, nil, "would be flagged: size"},
		{"lint bad name", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Name = "../x" }, nil, "name-format"},
		{"lint repos outside the store", func(_ *testing.T, _ *fixture, f *fact.Fact) {
			f.Metadata.Repos = []string{"../../etc"}
		}, nil, "repos-format"},
		{"lint dangling link", func(_ *testing.T, _ *fixture, f *fact.Fact) { f.Body = "See [[missing-fact]].\n" }, nil, "wikilink-dangling"},
		{"secret by rule set", func(_ *testing.T, _ *fixture, f *fact.Fact) {
			f.Body = "the key is " + "AK" + "IA" + "IOSFODNN7EXAMPLE" + "\n"
		}, nil, "aws"},
		{"secret by scanner", func(t *testing.T, fx *fixture, _ *fact.Fact) {
			fx.deps.Scanner = gate.Scanner{Bin: script(t, `printf '%s' '[{"RuleID":"fake"}]'`)}
		}, nil, "secret scan matched: fake"},
		{"not a fact", nil, []byte("no frontmatter\n"), "not a fact"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := setup(t, "work")
			f := proposedFact("served-fact")
			raw := tt.raw
			if raw == nil {
				tt.edit(t, &fx, &f)
				raw = marshal(t, f)
			}
			res, err := publish(t, fx, raw)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("result = %+v, err = %v; want a refusal naming %q", res, err, tt.want)
			}
			if !errors.Is(err, ErrRefusal) {
				t.Errorf("err = %v, want a refusal", err)
			}
			if strings.Contains(err.Error(), "IOSFODNN7EXAMPLE") {
				t.Errorf("refusal %q leaks the matched text", err)
			}
			assertNothingWritten(t, fx)
			if h := head(t, fx.cfg.PersonalStore); h != "" {
				t.Errorf("HEAD = %s, want no commit", h)
			}
		})
	}
}

func TestPublishRefusesScannerFailure(t *testing.T) {
	fx := setup(t, "work")
	fx.deps.Scanner = gate.Scanner{Bin: script(t, "exit 3")}
	_, err := publish(t, fx, marshal(t, proposedFact("served-fact")))
	if err == nil || !strings.Contains(err.Error(), "secret scanner unavailable") {
		t.Fatalf("err = %v, want the scanner failure", err)
	}
	if errors.Is(err, ErrRefusal) {
		t.Errorf("err = %v: a scanner failure is the machinery failing, not a refusal", err)
	}
	assertNothingWritten(t, fx)
}

func TestPublishRefusesUnknownStore(t *testing.T) {
	fx := setup(t, "work")
	_, err := Publish(context.Background(), fx.cfg, route.StoreID("elsewhere"), marshal(t, proposedFact("served-fact")), PublishOptions{CallerUID: callerUID}, fx.deps)
	if !errors.Is(err, ErrRefusal) || !strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("err = %v, want a refusal naming the store", err)
	}
	assertNothingWritten(t, fx)
}

func TestPublishRefusesDuplicateInCheckout(t *testing.T) {
	fx := setup(t, "work")
	raw := marshal(t, proposedFact("dup-fact"))
	if _, err := publish(t, fx, raw); err != nil {
		t.Fatal(err)
	}
	before := head(t, fx.cfg.PersonalStore)
	_, err := publish(t, fx, raw)
	if !errors.Is(err, ErrRefusal) || !strings.Contains(err.Error(), `"dup-fact" already exists`) {
		t.Fatalf("err = %v, want a duplicate-name refusal", err)
	}
	if after := head(t, fx.cfg.PersonalStore); after != before {
		t.Errorf("HEAD moved from %s to %s", before, after)
	}
}

// TestPublishIgnoresLocalLayer: the service checks duplicates against the
// checkout only, since the local layer is the caller's and the client
// already checked it.
func TestPublishIgnoresLocalLayer(t *testing.T) {
	fx := setup(t, "work")
	req := request("held-locally", personalRepo)
	req.External = true
	if res, err := Add(context.Background(), fx.cfg, req, fx.deps); err != nil || res.Outcome != "flagged" {
		t.Fatalf("flagged add = %+v, %v", res, err)
	}
	if _, err := publish(t, fx, marshal(t, proposedFact("held-locally"))); err != nil {
		t.Fatalf("publish = %v, want the local layer ignored", err)
	}
}

func TestPublishRefusesSymlinkedDestination(t *testing.T) {
	fx := setup(t, "work")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(fx.cfg.PersonalStore, "hookyard")); err != nil {
		t.Fatal(err)
	}
	_, err := publish(t, fx, marshal(t, proposedFact("redirected-fact")))
	if !errors.Is(err, ErrRefusal) || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("err = %v, want a symlink refusal", err)
	}
	if got := files(t, outside); len(got) != 0 {
		t.Errorf("outside the store holds %v", got)
	}
}

func TestPublish(t *testing.T) {
	fx := setup(t, "work")
	f := proposedFact("served-fact")
	raw := marshal(t, f)
	res, err := publish(t, fx, raw)
	if err != nil {
		t.Fatal(err)
	}
	checkout := checkoutRoot(t, fx.cfg, route.StorePersonal)
	want := checkout.PathFor(f, "")
	if res.Outcome != "published" || res.Store != route.StorePersonal || res.Path != want || res.Warning != "" || len(res.Reasons) != 0 {
		t.Fatalf("result = %+v, want published personal at %s", res, want)
	}

	got, err := os.ReadFile(want) //nolint:gosec // test reads the path it just published
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Errorf("published bytes differ from the request:\n got %q\nwant %q", got, raw)
	}
	m := readFact(t, want).Metadata
	if m.Confidence != "proposed" || m.NodeType != "memory" || len(m.Flags) != 0 || m.Modified != "2026-09-30T12:34:56.789Z" {
		t.Errorf("metadata = %+v, want the client's fields untouched", m)
	}
	if p := m.Provenance; p == nil || p.Engine != "claude" || p.Session != "s1" || p.Host != "laptop" {
		t.Errorf("provenance = %+v, want the client's", p)
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("mode = %v, want 0640", perm)
	}
	if idx, err := os.Stat(filepath.Join(checkout.Path, store.IndexFile)); err != nil || idx.Mode().Perm() != 0o640 {
		t.Errorf("index stat = %v, %v, want mode 0640", idx, err)
	}
	if !indexLists(t, checkout, "served-fact") {
		t.Error("checkout MEMORY.md does not list the fact")
	}

	msg := strings.TrimSpace(git(t, fx.cfg.PersonalStore, "log", "-1", "--format=%B"))
	if msg != "priors: add served-fact\n\nPriors-Caller-Uid: 1234" {
		t.Errorf("commit message = %q", msg)
	}
	if uid := strings.TrimSpace(git(t, fx.cfg.PersonalStore, "log", "-1", "--format=%(trailers:key=Priors-Caller-Uid,valueonly)")); uid != "1234" {
		t.Errorf("Priors-Caller-Uid trailer = %q, want 1234", uid)
	}
	committed := strings.Fields(git(t, fx.cfg.PersonalStore, "log", "-1", "--name-only", "--format="))
	if strings.Join(committed, " ") != "MEMORY.md hookyard/served-fact.md" {
		t.Errorf("last commit touched %v", committed)
	}
	committest.AssertHeadIndexInTree(t, fx.cfg.PersonalStore)
}

// TestPublishTakesNoStoreLock: the store service serialises its own
// writers, so Publish and IndexCheckout must not wait on the caller's
// state-dir lock (which the service cannot reach anyway).
func TestPublishTakesNoStoreLock(t *testing.T) {
	fx := setup(t, "work")
	unlock, err := store.Lock(fx.cfg, string(route.StorePersonal))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	done := make(chan error, 1)
	go func() {
		ctx := context.Background()
		opt := PublishOptions{CallerUID: callerUID}
		if _, err := Publish(ctx, fx.cfg, route.StorePersonal, marshal(t, proposedFact("unlocked-fact")), opt, fx.deps); err != nil {
			done <- err
			return
		}
		_, err := IndexCheckout(ctx, fx.cfg, route.StorePersonal, opt, fx.deps)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Publish or IndexCheckout waited on the store lock")
	}
}

func TestIndexCheckout(t *testing.T) {
	fx := setup(t, "work")
	f := proposedFact("hand-placed")
	checkout := checkoutRoot(t, fx.cfg, route.StorePersonal)
	path := checkout.PathFor(f, "")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	if err := os.WriteFile(path, marshal(t, f), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	broken := filepath.Join(fx.cfg.PersonalStore, "hookyard", "broken.md")
	if err := os.WriteFile(broken, []byte("no frontmatter\n"), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}

	opt := PublishOptions{CallerUID: callerUID}
	res, err := IndexCheckout(context.Background(), fx.cfg, route.StorePersonal, opt, fx.deps)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(fx.cfg.PersonalStore, store.IndexFile)
	if res.Outcome != "indexed" || res.Store != route.StorePersonal || res.Path != index {
		t.Fatalf("result = %+v, want indexed with the index path", res)
	}
	if len(res.Reports) != 1 || !strings.HasPrefix(res.Reports[0], "skipped hookyard/broken.md") {
		t.Errorf("reports = %q, want the skipped broken fact", res.Reports)
	}
	if !indexLists(t, checkout, "hand-placed") {
		t.Error("MEMORY.md does not list the fact")
	}
	// The broken file fails the commit gate, so the commit is held back and
	// the warning says why.
	if !strings.Contains(res.Warning, "hookyard/broken.md") {
		t.Errorf("warning = %q, want it to name hookyard/broken.md", res.Warning)
	}

	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	res, err = IndexCheckout(context.Background(), fx.cfg, route.StorePersonal, opt, fx.deps)
	if err != nil {
		t.Fatal(err)
	}
	// The index already lists exactly the facts, so nothing changed and
	// nothing is committed.
	if res.Outcome != "indexed" || res.Path != "" || res.Warning != "" {
		t.Fatalf("result = %+v, want indexed and unchanged", res)
	}
	if h := head(t, fx.cfg.PersonalStore); h != "" {
		t.Fatalf("HEAD = %s, want no commit for an unchanged index", h)
	}

	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	res, err = IndexCheckout(context.Background(), fx.cfg, route.StorePersonal, opt, fx.deps)
	if err != nil || res.Path != index || res.Warning != "" {
		t.Fatalf("result = %+v, %v; want the index rewritten and committed", res, err)
	}
	msg := strings.TrimSpace(git(t, fx.cfg.PersonalStore, "log", "-1", "--format=%B"))
	if msg != "priors: regenerate index\n\nPriors-Caller-Uid: 1234" {
		t.Errorf("commit message = %q", msg)
	}
	committest.AssertHeadIndexInTree(t, fx.cfg.PersonalStore)
}

func TestIndexCheckoutRefusesUnknownStore(t *testing.T) {
	fx := setup(t, "work")
	_, err := IndexCheckout(context.Background(), fx.cfg, route.StoreID("elsewhere"), PublishOptions{CallerUID: callerUID}, fx.deps)
	if !errors.Is(err, ErrRefusal) || !strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("err = %v, want a refusal naming the store", err)
	}
}

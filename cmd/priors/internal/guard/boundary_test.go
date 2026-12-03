package guard

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noamsto/hookyard/cmd/priors/internal/gate"
)

const (
	storeUID = 4242
	callerID = 1000
)

// fakeEntry is what fakeProbe answers for one path. The zero value is a dir
// owned by root that the caller may not write.
type fakeEntry struct {
	uid      uint32
	file     bool
	writable bool
	// missing makes owner fail as if the path did not exist.
	missing bool
}

// fakeProbe answers from entries, and counts the questions it is asked.
type fakeProbe struct {
	entries map[string]fakeEntry
	calls   int
}

func (f *fakeProbe) get(p string) fakeEntry {
	f.calls++
	return f.entries[p]
}

func (f *fakeProbe) owner(p string) (uint32, bool, error) {
	e := f.get(p)
	if e.missing {
		return 0, false, fs.ErrNotExist
	}
	return e.uid, !e.file, nil
}

func (f *fakeProbe) writable(p string) bool { return f.get(p).writable }

func (f *fakeProbe) euid() uint32 {
	f.calls++
	return callerID
}

// storeTree writes a checkout under a temp dir and returns its path.
func storeTree(t *testing.T, parent string) string {
	t.Helper()
	store := filepath.Join(parent, "store")
	for _, name := range []string{"MEMORY.md", "facts/a.md", ".git/config", ".git/hooks/pre-commit.sample", ".git/objects/ab/cdef", ".git/objects/pack/pack-1.pack", ".git/objects/info/alternates"} {
		p := filepath.Join(store, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A symlink to a dir holds nothing the walk descends into.
	for link, target := range map[string]string{".git/hooks/post-commit": "pre-commit.sample", ".git/hooks/d": "../../facts"} {
		if err := os.Symlink(target, filepath.Join(store, link)); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// detectionGuard is a guard over stores with the boundary on, asking fp.
func detectionGuard(fp probe, stores ...string) *Guard {
	p := Paths{Boundary: &Boundary{UID: storeUID}}
	for i, s := range stores {
		p.Stores = append(p.Stores, Store{Name: string(rune('a' + i)), Path: s})
	}
	g := New(p, &gate.Host{})
	g.probe = fp
	return g
}

func TestBoundaryDetection(t *testing.T) {
	for _, c := range []struct {
		name string
		// entries maps a path relative to the store (".." for its parent)
		// to the probe's answer; the store root is owned by storeUID unless
		// a row says otherwise.
		entries map[string]fakeEntry
		// budget and objects, when set, replace walkBudget and objectBudget.
		budget, objects int
		// why is the failure's reason, relative paths joined to the store;
		// "" means the boundary holds.
		why string
	}{
		{name: "holds"},
		{name: "ancestor writable", entries: map[string]fakeEntry{"..": {writable: true}}, why: "@S/.. is writable"},
		{name: "ancestor owned by the caller", entries: map[string]fakeEntry{"..": {uid: callerID}}, why: "@S/.. is owned by uid 1000 (the caller)"},
		{name: "root owned by another uid", entries: map[string]fakeEntry{".": {uid: 7}}, why: "@S is owned by uid 7, not the store account's uid 4242"},
		{name: "root not a dir", entries: map[string]fakeEntry{".": {uid: storeUID, file: true}}, why: "@S is not a directory"},
		{name: "root writable", entries: map[string]fakeEntry{".": {uid: storeUID, writable: true}}, why: "@S is writable"},
		{name: ".git is a regular file", entries: map[string]fakeEntry{".git": {uid: storeUID, file: true}}, why: "@S/.git is not a directory"},
		{name: ".git is missing", entries: map[string]fakeEntry{".git": {missing: true}}, why: "@S/.git cannot be read: file does not exist"},
		{name: "file inside writable", entries: map[string]fakeEntry{"facts/a.md": {file: true, writable: true}}, why: "@S/facts/a.md is writable"},
		{name: "dir inside owned by the caller", entries: map[string]fakeEntry{"facts": {uid: callerID}}, why: "@S/facts is owned by uid 1000 (the caller)"},
		{name: "git config owned by the caller", entries: map[string]fakeEntry{".git/config": {uid: callerID, file: true}}, why: "@S/.git/config is owned by uid 1000 (the caller)"},
		{name: "loose object owned by the store account passes", entries: map[string]fakeEntry{".git/objects/ab/cdef": {uid: storeUID, file: true}}},
		{name: "loose object owned by the caller", entries: map[string]fakeEntry{".git/objects/ab/cdef": {uid: callerID, file: true}}, why: "@S/.git/objects/ab/cdef is owned by uid 1000 (the caller)"},
		{name: "loose object writable", entries: map[string]fakeEntry{".git/objects/ab/cdef": {file: true, writable: true}}, why: "@S/.git/objects/ab/cdef is writable"},
		{name: "pack owned by the caller", entries: map[string]fakeEntry{".git/objects/pack/pack-1.pack": {uid: callerID, file: true}}, why: "@S/.git/objects/pack/pack-1.pack is owned by uid 1000 (the caller)"},
		{name: "alternates writable", entries: map[string]fakeEntry{".git/objects/info/alternates": {uid: storeUID, file: true, writable: true}}, why: "@S/.git/objects/info/alternates is writable"},
		{name: "object dir writable", entries: map[string]fakeEntry{".git/objects/ab": {writable: true}}, why: "@S/.git/objects/ab is writable"},
		// access() follows a link, so the probe's writable answers for its
		// target; the owner rule asks for the link itself.
		{name: "symlink to a writable target", entries: map[string]fakeEntry{".git/hooks/post-commit": {uid: storeUID, file: true, writable: true}}, why: "@S/.git/hooks/post-commit is writable"},
		{name: "symlink to an unwritable target passes", entries: map[string]fakeEntry{".git/hooks/post-commit": {uid: storeUID, file: true}}},
		{name: "symlink owned by the caller", entries: map[string]fakeEntry{".git/hooks/post-commit": {uid: callerID, file: true}}, why: "@S/.git/hooks/post-commit is owned by uid 1000 (the caller)"},
		{name: "symlinked dir not followed", entries: map[string]fakeEntry{".git/hooks/d/a.md": {file: true, writable: true}}},
		{name: "walk budget exceeded", budget: 3, why: "@S holds more than 3 entries outside .git/objects"},
		{name: "object budget exceeded", objects: 2, why: "@S holds more than 2 files under .git/objects (git gc packs them)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.budget != 0 {
				old := walkBudget
				walkBudget = c.budget
				t.Cleanup(func() { walkBudget = old })
			}
			if c.objects != 0 {
				old := objectBudget
				objectBudget = c.objects
				t.Cleanup(func() { objectBudget = old })
			}
			store := storeTree(t, tempDir(t))
			fp := &fakeProbe{entries: map[string]fakeEntry{store: {uid: storeUID}}}
			for rel, e := range c.entries {
				fp.entries[filepath.Clean(filepath.Join(store, rel))] = e
			}
			holds, why := detectionGuard(fp, store).boundaryHolds()
			want := strings.ReplaceAll(c.why, "@S/..", filepath.Dir(store))
			want = strings.ReplaceAll(want, "@S", store)
			if holds != (c.why == "") || why != want {
				t.Errorf("boundaryHolds() = %v, %q; want %v, %q", holds, why, c.why == "", want)
			}
		})
	}
}

// TestBoundaryPhysicalAncestors checks the ancestors of the store path as
// resolved, as well as written.
func TestBoundaryPhysicalAncestors(t *testing.T) {
	dir := tempDir(t)
	real := filepath.Join(dir, "real")
	resolved := storeTree(t, real)
	if err := os.Symlink(real, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "alias", "store")
	fp := &fakeProbe{entries: map[string]fakeEntry{resolved: {uid: storeUID}}}
	if holds, why := detectionGuard(fp, store).boundaryHolds(); !holds {
		t.Fatalf("boundaryHolds() = false, %q; want true", why)
	}
	fp.entries[real] = fakeEntry{writable: true}
	if holds, why := detectionGuard(fp, store).boundaryHolds(); holds || why != real+" is writable" {
		t.Errorf("boundaryHolds() = %v, %q; want false, %q", holds, why, real+" is writable")
	}
	delete(fp.entries, real)
	fp.entries[filepath.Join(dir, "alias")] = fakeEntry{uid: callerID}
	if holds, why := detectionGuard(fp, store).boundaryHolds(); holds || !strings.Contains(why, filepath.Join(dir, "alias")+" is owned by uid 1000") {
		t.Errorf("boundaryHolds() = %v, %q; want the literal ancestor named", holds, why)
	}
}

func TestBoundaryWalkError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a dir whatever its mode")
	}
	store := storeTree(t, tempDir(t))
	facts := filepath.Join(store, "facts")
	if err := os.Chmod(facts, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(facts, 0o755) })
	fp := &fakeProbe{entries: map[string]fakeEntry{store: {uid: storeUID}}}
	holds, why := detectionGuard(fp, store).boundaryHolds()
	if holds || !strings.HasPrefix(why, facts+" cannot be walked") {
		t.Errorf("boundaryHolds() = %v, %q; want %s named as unwalkable", holds, why, facts)
	}
}

func TestBoundaryTwoStores(t *testing.T) {
	a, b := storeTree(t, tempDir(t)), storeTree(t, tempDir(t))
	fp := &fakeProbe{entries: map[string]fakeEntry{a: {uid: storeUID}, b: {uid: storeUID}}}
	if holds, why := detectionGuard(fp, a, b).boundaryHolds(); !holds {
		t.Errorf("both hold: boundaryHolds() = false, %q", why)
	}
	fp.entries[b] = fakeEntry{uid: 7}
	if holds, why := detectionGuard(fp, a, b).boundaryHolds(); holds || !strings.HasPrefix(why, b+" is owned by uid 7") {
		t.Errorf("second fails: boundaryHolds() = %v, %q; want %s named", holds, why, b)
	}
	fp.entries[b] = fakeEntry{uid: storeUID}
	fp.entries[a] = fakeEntry{uid: 7}
	if holds, why := detectionGuard(fp, a, b).boundaryHolds(); holds || !strings.HasPrefix(why, a+" is owned by uid 7") {
		t.Errorf("first fails: boundaryHolds() = %v, %q; want %s named", holds, why, a)
	}
}

func TestBoundaryNoStore(t *testing.T) {
	fp := &fakeProbe{}
	if holds, why := detectionGuard(fp).boundaryHolds(); holds || why != "no store is configured" {
		t.Errorf("boundaryHolds() = %v, %q; want false, no store", holds, why)
	}
}

func TestBoundaryOffAsksNothing(t *testing.T) {
	store := storeTree(t, tempDir(t))
	fp := &fakeProbe{}
	g := New(Paths{Stores: []Store{{"personal", store}}}, &gate.Host{})
	g.probe = fp
	if holds, why := g.boundaryHolds(); holds || why != "" {
		t.Errorf("boundaryHolds() = %v, %q; want false, \"\"", holds, why)
	}
	if r := g.uncertain("reason"); r != "reason" {
		t.Errorf("uncertain = %q; want the reason unchanged", r)
	}
	if fp.calls != 0 {
		t.Errorf("the probe was asked %d times with the boundary off", fp.calls)
	}
}

// TestBoundaryDetectsOnceAndLazily checks that detection runs once per guard,
// and not for a command the guard reads.
func TestBoundaryDetectsOnceAndLazily(t *testing.T) {
	sb := newSandbox(t)
	fp := &fakeProbe{entries: map[string]fakeEntry{sb.store: {uid: storeUID}}}
	g := sb.boundaryGuard(fp)
	if r := runOn(sb, g, call{input: bash("echo x > @H/work/f; cat @H/notes/MEMORY.md")}); r != "" || fp.calls != 0 {
		t.Fatalf("readable command: reason %q, %d probe calls; want allowed and none", r, fp.calls)
	}
	if r := runOn(sb, g, call{input: bash(`d=~/no; find $d\tes -delete`)}); r != "" || fp.calls == 0 {
		t.Fatalf("unreadable command: reason %q, %d probe calls; want allowed after detection", r, fp.calls)
	}
	n := fp.calls
	if r := runOn(sb, g, call{input: bash(`d=~/yes; find $d\tes -delete`)}); r != "" || fp.calls != n {
		t.Errorf("second unreadable command: reason %q, %d more probe calls; want none", r, fp.calls-n)
	}
}

// TestBoundaryRealEntryOwnedByCaller checks the default probe's owner rule:
// an entry the caller may not write but owns fails.
func TestBoundaryRealEntryOwnedByCaller(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write whatever the mode")
	}
	dir := tempDir(t)
	file, sub := filepath.Join(dir, "f"), filepath.Join(dir, "d")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, sub} {
		if err := os.Chmod(p, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
		err := checkEntry(osProbe{}, p)
		if err == nil || !strings.Contains(err.Error(), p+" is owned by uid") || !strings.Contains(err.Error(), "(the caller)") {
			t.Errorf("checkEntry(%s) = %v; want owned by the caller", p, err)
		}
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkEntry(osProbe{}, file); err == nil || err.Error() != file+" is writable" {
		t.Errorf("checkEntry(%s) = %v; want writable", file, err)
	}
}

// TestBoundaryRealSymlinkFollowed checks the default probe on a symlink:
// writability is its target's, so a link to a writable file fails.
func TestBoundaryRealSymlinkFollowed(t *testing.T) {
	dir := tempDir(t)
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := checkEntry(osProbe{}, link); err == nil || err.Error() != link+" is writable" {
		t.Errorf("checkEntry(%s) = %v; want writable", link, err)
	}
}

// boundaryGuard is a guard over the sandbox's paths with the boundary on,
// asking fp.
func (sb sandbox) boundaryGuard(fp probe) *Guard {
	g := New(Paths{
		Stores:   []Store{{"personal", sb.store}},
		State:    filepath.Join(sb.home, ".local/state/priors"),
		Config:   filepath.Join(sb.home, ".config/priors/config.toml"),
		Boundary: &Boundary{UID: storeUID},
	}, sb.guard.host)
	g.probe = fp
	return g
}

// runOn is sb.run on g.
func runOn(sb sandbox, g *Guard, c call) string {
	cwd := sb.work
	if c.cwd != "" {
		cwd = filepath.Join(sb.home, c.cwd)
	}
	tool := c.tool
	if tool == "" {
		tool = "Bash"
	}
	return g.Check(cwd, tool, json.RawMessage(strings.ReplaceAll(c.input, "@H", sb.home)))
}

// notInPlace is the clause a failing detection's root reason adds.
const notInPlace = " (the filesystem boundary is not in place: / is writable)"

// boundaryPair runs c on the sandbox's guard with the boundary off, on a
// guard where it holds, and on one where detection fails.
func boundaryPair(t *testing.T, sb sandbox, c call) (off, on, failing string) {
	t.Helper()
	holding := sb.boundaryGuard(&fakeProbe{entries: map[string]fakeEntry{sb.store: {uid: storeUID}}})
	broken := sb.boundaryGuard(&fakeProbe{entries: map[string]fakeEntry{"/": {writable: true}}})
	return runOn(sb, sb.guard, c), runOn(sb, holding, c), runOn(sb, broken, c)
}

// TestBoundaryPairs holds each command the guard refuses only because it
// cannot read it: denied with the switch off, with the reason asserted, and
// allowed with the boundary in place. With the switch on and detection
// failing, the reason is today's plus the clause.
func TestBoundaryPairs(t *testing.T) {
	sb := newSandbox(t)
	for _, c := range []call{
		// The six commands the owner's sessions were refused (#284) no longer
		// reach this table: the guard allows a command it cannot read.
		{name: "unbounded: a find write from an unresolved start", want: "so it may write into a store", input: bash(`d=~/no; find $d\tes -delete`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.want = strings.ReplaceAll(c.want, "@H", sb.home)
			off, on, failing := boundaryPair(t, sb, c)
			wantDenied(t, c, off)
			if on != "" {
				t.Errorf("boundary in place: denied: %s", on)
			}
			if failing != off+notInPlace {
				t.Errorf("detection failing:\n got: %s\nwant: %s", failing, off+notInPlace)
			}
		})
	}
}

// TestBoundaryProvenWritesStayDenied holds writes the guard can prove land in
// a guarded path: denied alike with the boundary off, in place, or failing.
func TestBoundaryProvenWritesStayDenied(t *testing.T) {
	sb := newSandbox(t)
	for _, c := range []call{
		{name: "resolved target inside the store", want: "/notes/facts/z.md, inside the personal store", input: bash("echo x > @H/notes/facts/z.md")},
		{name: "ancestor of the store", want: "/*, which holds the personal store", input: bash("rm -rf /*")},
		{name: "opaque prefix inside the store", want: "which reaches into the personal store", input: bash("echo x > ~/notes/$(echo MEMORY.md)")},
		{name: "opaque prefix inside a store dir", want: `"@H/notes/facts/…", which reaches into the personal store`, input: bash("echo x > @H/notes/facts/$(date +%s).md")},
		{name: "writes while in the store", want: "and runs in", input: bash("cd @H/notes && touch x")},
		{name: "hard link to the config", want: "a hard link to", input: bash("echo y > ~/work/hcfg")},
		{name: "state dir", want: "inside priors' state dir", input: bash("echo x > @H/.local/state/priors/y")},
		{name: "config file", want: "priors' config file", input: bash("echo x > @H/dotfiles/priors.toml")},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.want = strings.ReplaceAll(c.want, "@H", sb.home)
			off, on, failing := boundaryPair(t, sb, c)
			wantDenied(t, c, off)
			if on != off || failing != off {
				t.Errorf("reasons differ:\n off: %s\n  on: %s\nfail: %s", off, on, failing)
			}
		})
	}
}

// TestBoundaryUnmatchedLinkAllowed checks a write to a file whose hard links
// the budgeted walk could not match. The config and indexes are matched
// before the walk, so an unmatched link is either a store file, which the
// kernel guards, or a file the guard does not protect.
func TestBoundaryUnmatchedLinkAllowed(t *testing.T) {
	old := linkBudget
	linkBudget = 0
	t.Cleanup(func() { linkBudget = old })
	sb := newSandbox(t)
	if err := os.WriteFile(filepath.Join(sb.home, "elsewhere/orig"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"elsewhere/lnk": "elsewhere/orig", "work/lnk": "dotfiles/priors.toml"} {
		if err := os.Link(filepath.Join(sb.home, target), filepath.Join(sb.home, link)); err != nil {
			t.Fatal(err)
		}
	}

	c := call{want: "has hard links the guard cannot match to a store file", input: bash("echo x > @H/elsewhere/lnk")}
	off, on, failing := boundaryPair(t, sb, c)
	wantDenied(t, c, off)
	if on != "" {
		t.Errorf("unmatched link, boundary in place: denied: %s", on)
	}
	if failing != off+notInPlace {
		t.Errorf("unmatched link, detection failing:\n got: %s\nwant: %s", failing, off+notInPlace)
	}

	// An unmatched link among an unresolved write's words must not hide a
	// word the guard can prove.
	c = call{want: "inside priors' state dir", input: bash(`sed -n 'w @H/elsewhere/lnk' f; sed -n 'w @H/.local/state/priors/y' f`)}
	off, on, _ = boundaryPair(t, sb, c)
	wantDenied(t, c, off)
	wantDenied(t, c, on)

	c = call{want: "/work/hcfg, a hard link to", input: bash("echo y > @H/work/hcfg")}
	off, on, _ = boundaryPair(t, sb, c)
	wantDenied(t, c, off)
	wantDenied(t, c, on)

	// The unmatched link is the first candidate; the next, a link to the
	// config, still denies.
	c = call{input: bash("cd @H/elsewhere && echo x > lnk")}
	off, on, _ = boundaryPair(t, sb, c)
	wantDenied(t, call{want: "/elsewhere/lnk, which has hard links the guard cannot match", input: c.input}, off)
	wantDenied(t, call{want: "/work/lnk, a hard link to", input: c.input}, on)
}

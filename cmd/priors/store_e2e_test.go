package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// personalStoreID is the personal store's id in the sandbox trust file,
// which names its service socket.
const personalStoreID = "personal-test"

const boundaryRefusal = " does not run through the store service yet (#284 follow-up); the checkout is owned by the store account"

// boundaryLines are the trust file's [boundary] table naming the test user
// as the store account, with extra lines appended to it.
func boundaryLines(extra ...string) []string {
	return append([]string{"[boundary]", fmt.Sprintf("store_uid = %d", os.Getuid())}, extra...)
}

// useSocketRoot points the sandbox's children at a fresh, empty socket root
// and returns it. It is short, since a unix socket path is.
func (sb *sandbox) useSocketRoot() string {
	sb.t.Helper()
	root, err := os.MkdirTemp("", "ps")
	if err != nil {
		sb.t.Fatal(err)
	}
	sb.t.Cleanup(func() { _ = os.RemoveAll(root) })
	sb.env = append(sb.env, "PRIORS_TEST_SOCKET_ROOT="+root)
	return root
}

// newBoundarySandbox is a personal sandbox whose trust file turns the
// boundary on, with its own socket root and no service listening.
func newBoundarySandbox(t *testing.T, extra ...string) (*sandbox, string) {
	t.Helper()
	sb := newSandbox(t, "personal")
	root := sb.useSocketRoot()
	sb.writeTrust(boundaryLines(extra...)...)
	return sb, root
}

// lockedBuffer is a bytes.Buffer safe to read while a child writes to it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// storeService stands in for the personal store's socket unit: it accepts
// on <root>/<store id>.sock and runs `priors store serve personal` for each
// connection, with the connection on its stdin and stdout.
type storeService struct {
	stderr lockedBuffer
	mu     sync.Mutex
	conns  int
}

func (s *storeService) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns
}

func (sb *sandbox) serveStore(root string) *storeService {
	sb.t.Helper()
	ln, err := net.Listen("unix", filepath.Join(root, personalStoreID+".sock"))
	if err != nil {
		sb.t.Fatal(err)
	}
	svc := &storeService{}
	env := sb.childEnv()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			svc.mu.Lock()
			svc.conns++
			svc.mu.Unlock()
			svc.serve(c, env)
		}
	}()
	sb.t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return svc
}

// serve runs one service process on c. The client reads until EOF, so every
// copy of the connection is closed once the process exits.
func (s *storeService) serve(c net.Conn, env []string) {
	f, err := c.(*net.UnixConn).File()
	_ = c.Close()
	if err != nil {
		_, _ = fmt.Fprintln(&s.stderr, "conn file:", err)
		return
	}
	defer func() { _ = f.Close() }()
	cmd := exec.Command(binPath, "store", "serve", "personal")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = f, f, &s.stderr
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		_, _ = fmt.Fprintln(&s.stderr, "store serve:", err)
	}
}

// wantConns checks how many connections the service accepted.
func (s *storeService) wantConns(t *testing.T, n int) {
	t.Helper()
	if got := s.count(); got != n {
		t.Fatalf("store service accepted %d connections, want %d\nservice stderr: %s", got, n, s.stderr.String())
	}
}

func (sb *sandbox) addThroughService(svc *storeService, repo, name, body string) result {
	sb.t.Helper()
	res := sb.run(body, "add", "--stdin", "--name", name, "--description", "through the service",
		"--type", "project", "--cwd", repo, "--session", "sess-1")
	if res.code != 0 {
		sb.t.Fatalf("add %s: exit %d\nstdout: %s\nstderr: %s\nservice stderr: %s", name, res.code, res.stdout, res.stderr, svc.stderr.String())
	}
	return res
}

func callerTrailer() string { return fmt.Sprintf("Priors-Caller-Uid: %d", os.Getuid()) }

// TestStoreServicePublishesAdd: under the boundary a published add goes
// through the store service, which commits it with the caller's uid.
func TestStoreServicePublishesAdd(t *testing.T) {
	sb, root := newBoundarySandbox(t)
	svc := sb.serveStore(root)
	repo := sb.repo(personalRemote)
	sb.record("sess-1")

	res := sb.addThroughService(svc, repo, "e2e-fact", "the body\n")
	path := filepath.Join(sb.personal, "demo", "e2e-fact.md")
	if want := "published personal " + path + "\n"; res.stdout != want {
		t.Fatalf("stdout %q, want %q", res.stdout, want)
	}
	svc.wantConns(t, 1)
	wantContains(t, "commit message", sb.gitOut(sb.personal, "log", "-1", "--format=%B"), "priors: add e2e-fact", callerTrailer())
	wantContains(t, "MEMORY.md", sb.readFile(filepath.Join(sb.personal, "MEMORY.md")), "e2e-fact")
	if st := sb.gitOut(sb.personal, "status", "--porcelain"); st != "" {
		t.Errorf("checkout left dirty:\n%s", st)
	}
}

// TestStoreServiceNotCalledForFlaggedAdd: a flagged fact stays in the local
// layer and never reaches the service.
func TestStoreServiceNotCalledForFlaggedAdd(t *testing.T) {
	sb, root := newBoundarySandbox(t)
	svc := sb.serveStore(root)
	repo := sb.repo(personalRemote)
	sb.record("sess-1")

	res := sb.addThroughService(svc, repo, "linky-fact", "see https://example.com/docs for details\n")
	path := filepath.Join(sb.state, "local", "personal", "demo", "linky-fact.md")
	wantContains(t, "add stdout", res.stdout, "flagged personal "+path+": ", "content:url")
	if _, err := os.Stat(path); err != nil {
		t.Errorf("fact not in the local layer: %v", err)
	}
	svc.wantConns(t, 0)
}

// TestStoreServiceIndexWrite: under the boundary index --write regenerates
// the checkout's index through the service, which commits it.
func TestStoreServiceIndexWrite(t *testing.T) {
	sb, root := newBoundarySandbox(t)
	svc := sb.serveStore(root)
	repo := sb.repo(personalRemote)
	sb.record("sess-1")
	sb.addThroughService(svc, repo, "e2e-fact", "the body\n")

	// Make the committed index stale.
	index := filepath.Join(sb.personal, "MEMORY.md")
	var kept []string
	for _, line := range strings.SplitAfter(sb.readFile(index), "\n") {
		if !strings.Contains(line, "e2e-fact") {
			kept = append(kept, line)
		}
	}
	sb.writeFile(index, strings.Join(kept, ""))
	sb.git(sb.personal, "commit", "-q", "-a", "-m", "stale index")
	stale := sb.head(sb.personal)

	res := sb.run("", "index", "--write")
	wantExit(t, res, 0)
	wantContains(t, "index --write stdout", res.stdout, "wrote "+index)
	svc.wantConns(t, 2)
	if sb.head(sb.personal) == stale {
		t.Fatalf("index --write made no commit\nstderr: %s\nservice stderr: %s", res.stderr, svc.stderr.String())
	}
	wantContains(t, "commit message", sb.gitOut(sb.personal, "log", "-1", "--format=%B"), "priors: regenerate index", callerTrailer())
	wantContains(t, "MEMORY.md", sb.readFile(index), "e2e-fact")

	// A current index is left alone, and the service still answers.
	res = sb.run("", "index", "--write")
	wantExit(t, res, 0)
	if res.stdout != "" {
		t.Errorf("index --write on a current index printed %q", res.stdout)
	}
	svc.wantConns(t, 3)
}

// TestStoreBoundaryRefusesUnservedCommands: commands with no service op
// refuse under the boundary before doing anything.
func TestStoreBoundaryRefusesUnservedCommands(t *testing.T) {
	sb, root := newBoundarySandbox(t)
	svc := sb.serveStore(root)
	sb.putFact(sb.personal, "demo/h.md", newFact("h", "demo", "project"))
	before := filesUnder(t, sb.personal)
	for _, tc := range []struct {
		cmd  string
		args []string
	}{
		{"priors import", []string{"import"}},
		{"priors lint --move-flagged", []string{"lint", "--move-flagged"}},
	} {
		res := sb.run("", tc.args...)
		wantExit(t, res, 1)
		if want := "refused: " + tc.cmd + boundaryRefusal + "\n"; res.stderr != want {
			t.Errorf("%v stderr %q, want %q", tc.args, res.stderr, want)
		}
	}
	if after := filesUnder(t, sb.personal); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("the checkout changed:\nbefore %v\nafter  %v", before, after)
	}
	if res := sb.run("", "lint"); strings.Contains(res.stderr, boundaryRefusal) {
		t.Errorf("plain lint refused under the boundary: %s", res.stderr)
	}
	svc.wantConns(t, 0)
}

// TestStoreServiceUnreachable: with nothing listening, a published add
// refuses and names the socket.
func TestStoreServiceUnreachable(t *testing.T) {
	sb, root := newBoundarySandbox(t)
	repo := sb.repo(personalRemote)
	sb.record("sess-1")

	res := sb.run("the body\n", "add", "--stdin", "--name", "e2e-fact", "--description", "d",
		"--type", "project", "--cwd", repo, "--session", "sess-1")
	wantExit(t, res, 1)
	wantContains(t, "add stderr", res.stderr, "refused: ", filepath.Join(root, personalStoreID+".sock"))
	if _, err := os.Stat(filepath.Join(sb.personal, "demo", "e2e-fact.md")); !os.IsNotExist(err) {
		t.Errorf("the fact reached the checkout: %v", err)
	}
}

// denyReason is the deny reason of a pre_tool reply.
func denyReason(t *testing.T, stdout string) string {
	t.Helper()
	wantDeny(t, stdout)
	var out struct {
		HookSpecificOutput struct {
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	return out.HookSpecificOutput.PermissionDecisionReason
}

// TestPreToolBoundaryNotInPlace: with the switch on and detection failing
// (the test user owns the store), a call the guard cannot read is still
// denied, and the reason says why the boundary does not hold.
func TestPreToolBoundaryNotInPlace(t *testing.T) {
	input, _ := json.Marshal(map[string]string{"command": `d=~/no; find $d\tes -delete`})
	sb := newSandbox(t, "personal")
	envelope := sb.toolEnvelope("pre_tool", "sess-1", "Bash", string(input), `null`)

	res := sb.run(envelope)
	wantExit(t, res, 0)
	strict := denyReason(t, res.stdout)
	if strings.Contains(strict, "filesystem boundary") {
		t.Fatalf("without [boundary] the reason names the boundary: %s", strict)
	}

	sb.writeTrust(boundaryLines()...)
	res = sb.run(envelope)
	wantExit(t, res, 0)
	reason := denyReason(t, res.stdout)
	if !strings.HasPrefix(reason, strict+" (the filesystem boundary is not in place: ") || !strings.HasSuffix(reason, ")") {
		t.Errorf("reason %q, want %q plus the boundary clause", reason, strict)
	}
}

// TestStoreServicePushes: the service's commit runs the push gate, so with
// push on in [boundary] a published add lands on the pinned remote.
func TestStoreServicePushes(t *testing.T) {
	sb := newSandbox(t, "personal")
	bare := filepath.Join(sb.dir, "remote.git")
	sb.git(sb.dir, "init", "-q", "--bare", "-b", "main", bare)
	sb.personalRemote = "ssh://fake" + bare
	sb.writeTrust()
	sb.git(sb.personal, "remote", "add", "origin", sb.personalRemote)
	sb.putFact(sb.personal, "demo/h.md", newFact("h", "demo", "project"))
	sb.indexWrite()
	sb.git(sb.personal, "push", "-q", bare, "HEAD:main")
	sb.git(sb.personal, "update-ref", "refs/remotes/origin/main", "HEAD")
	sb.git(sb.personal, "config", "branch.main.remote", "origin")
	sb.git(sb.personal, "config", "branch.main.merge", "refs/heads/main")
	before := sb.head(sb.personal)

	root := sb.useSocketRoot()
	sb.writeTrust(boundaryLines("push = true")...)
	svc := sb.serveStore(root)
	repo := sb.repo(personalRemote)
	sb.record("sess-1")

	res := sb.addThroughService(svc, repo, "pushed-fact", "the body\n")
	wantContains(t, "add stdout", res.stdout, "published personal "+filepath.Join(sb.personal, "demo", "pushed-fact.md"))
	if strings.Contains(res.stderr, "not pushed") {
		t.Fatalf("the service did not push: %s\nservice stderr: %s", res.stderr, svc.stderr.String())
	}
	svc.wantConns(t, 1)
	head := sb.head(sb.personal)
	if head == before {
		t.Fatal("the service made no commit")
	}
	if got := sb.ref(bare, "main"); got != head {
		t.Fatalf("bare main = %s, want the checkout's HEAD %s\nstderr: %s\nservice stderr: %s", got, head, res.stderr, svc.stderr.String())
	}
}

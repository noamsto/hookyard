package storesvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/config"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/write"
)

const testStoreUID = 4242

// socketPair returns the server's end and the client's end of a connected
// unix stream socket pair.
func socketPair(t *testing.T) (server, client *os.File) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	server = os.NewFile(uintptr(fds[0]), "server")
	client = os.NewFile(uintptr(fds[1]), "client")
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	return server, client
}

// send writes body from the client end and half-closes it.
func send(t *testing.T, client *os.File, body string) {
	t.Helper()
	if _, err := client.WriteString(body); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Shutdown(int(client.Fd()), syscall.SHUT_WR); err != nil {
		t.Fatal(err)
	}
}

// checkout is a temp store dir with a .git dir for the service lock.
func checkout(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeEnv is a service env whose uids match the boundary, whose peer is
// uid 777, and whose ops fail the test unless a case replaces them.
func fakeEnv(t *testing.T) (Env, *config.Config) {
	t.Helper()
	cfg := &config.Config{
		Profile:       "personal",
		PersonalStore: checkout(t),
		Boundary:      &config.Boundary{UID: testStoreUID, Push: true},
	}
	return Env{
		LoadTrust: func() (config.Config, error) { return *cfg, nil },
		UID:       func() int { return testStoreUID },
		EUID:      func() int { return testStoreUID },
		PeerUID:   func(*os.File) (uint32, error) { return 777, nil },
		Publish: func(context.Context, config.Config, route.StoreID, []byte, write.PublishOptions) (write.Result, error) {
			t.Error("Publish called")
			return write.Result{}, nil
		},
		Index: func(context.Context, config.Config, route.StoreID, write.PublishOptions) (write.Result, error) {
			t.Error("Index called")
			return write.Result{}, nil
		},
	}, cfg
}

// serve runs Serve over a socket pair with body as the request, and returns
// the exit code, stderr, and whatever the server wrote to the connection.
func serve(t *testing.T, args []string, body string, env Env) (code int, stderr, reply string) {
	t.Helper()
	server, client := socketPair(t)
	send(t, client, body)
	var errb bytes.Buffer
	code = Serve(context.Background(), server, args, &errb, env)
	_ = server.Close()
	out, err := io.ReadAll(client)
	// Closing a socket with the request unread resets it: no reply.
	if err != nil && (!errors.Is(err, syscall.ECONNRESET) || len(out) > 0) {
		t.Fatal(err)
	}
	return code, errb.String(), string(out)
}

func decodeReply(t *testing.T, reply string) Response {
	t.Helper()
	resp, err := decodeResponse([]byte(reply))
	if err != nil {
		t.Fatalf("reply %q: %v", reply, err)
	}
	return resp
}

const publishBody = `{"v":1,"op":"publish","fact":"---\nname: x\n---\nbody\n"}`

func TestServeBadArgsExits2ReadingNothing(t *testing.T) {
	env, _ := fakeEnv(t)
	env.LoadTrust = func() (config.Config, error) {
		t.Error("LoadTrust called")
		return config.Config{}, nil
	}
	server, client := socketPair(t)
	send(t, client, publishBody)
	var errb bytes.Buffer
	if code := Serve(context.Background(), server, []string{"serve", "../personal"}, &errb, env); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "unknown store") {
		t.Errorf("stderr = %q", errb.String())
	}
	// The request is still unread on the server's end.
	left, err := io.ReadAll(server)
	if err != nil {
		t.Fatal(err)
	}
	if string(left) != publishBody {
		t.Errorf("unread = %q, want the whole request", left)
	}
}

func TestServeRefusesBeforeThePeer(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		modify func(*Env, *config.Config)
		want   string
	}{
		{"trust file fails", []string{"serve", "personal"}, func(e *Env, _ *config.Config) {
			e.LoadTrust = func() (config.Config, error) {
				return config.Config{}, errors.New("trust file /etc/priors/trust.toml: absent")
			}
		}, "trust file /etc/priors/trust.toml: absent"},
		{"no boundary", []string{"serve", "personal"}, func(_ *Env, c *config.Config) { c.Boundary = nil }, "no [boundary]"},
		{"uid mismatch", []string{"serve", "personal"}, func(e *Env, _ *config.Config) {
			e.UID = func() int { return 1000 }
		}, "running as uid 1000 (euid 4242), but the trust file's store_uid is 4242"},
		{"euid mismatch", []string{"serve", "personal"}, func(e *Env, _ *config.Config) {
			e.EUID = func() int { return 0 }
		}, "running as uid 4242 (euid 0)"},
		{"work on a personal profile", []string{"serve", "work"}, func(*Env, *config.Config) {}, "the work store is not configured"},
		{"peer unreadable", []string{"serve", "personal"}, func(e *Env, _ *config.Config) {
			e.PeerUID = func(*os.File) (uint32, error) { return 0, errors.New("not a unix socket: boom") }
		}, "not a unix socket"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cfg := fakeEnv(t)
			tt.modify(&env, cfg)
			code, stderr, reply := serve(t, tt.args, publishBody, env)
			if code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if !strings.Contains(stderr, "refused") || !strings.Contains(stderr, tt.want) {
				t.Errorf("stderr = %q, want a refusal naming %q", stderr, tt.want)
			}
			if reply != "" {
				t.Errorf("reply = %q, want none before the peer is known", reply)
			}
		})
	}
}

func TestServeRefusesAPipe(t *testing.T) {
	env, _ := fakeEnv(t)
	env.PeerUID = peerUID
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	if _, err := w.WriteString(publishBody); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	var errb bytes.Buffer
	if code := Serve(context.Background(), r, []string{"serve", "personal"}, &errb, env); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(errb.String(), "not a unix socket") {
		t.Errorf("stderr = %q, want not a unix socket", errb.String())
	}
}

func TestPeerUIDRegularFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "f")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := peerUID(f); err == nil || !strings.Contains(err.Error(), "not a unix socket") {
		t.Errorf("peerUID(regular file) = %v, want not a unix socket", err)
	}
}

func TestPeerUIDSocketPair(t *testing.T) {
	server, _ := socketPair(t)
	uid, err := peerUID(server)
	if err != nil {
		t.Fatal(err)
	}
	if int(uid) != os.Getuid() {
		t.Errorf("peerUID = %d, want %d", uid, os.Getuid())
	}
}

func TestServeEchoesARequestRefusal(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field": `{"v":1,"op":"index","path":"/etc"}`,
		"version 2":     `{"v":2,"op":"index"}`,
		"empty":         ``,
	} {
		t.Run(name, func(t *testing.T) {
			env, _ := fakeEnv(t)
			code, stderr, reply := serve(t, []string{"serve", "personal"}, body, env)
			if code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			resp := decodeReply(t, reply)
			if resp.Refused == "" || resp.Outcome != "" || resp.Failed != "" {
				t.Errorf("reply = %+v, want only refused", resp)
			}
			if !strings.Contains(stderr, resp.Refused) {
				t.Errorf("stderr = %q, want the refusal logged", stderr)
			}
		})
	}
}

func TestServeDispatchesPublish(t *testing.T) {
	env, want := fakeEnv(t)
	env.PeerUID = peerUID
	var called bool
	env.Publish = func(_ context.Context, cfg config.Config, id route.StoreID, raw []byte, opt write.PublishOptions) (write.Result, error) {
		called = true
		if id != route.StorePersonal {
			t.Errorf("id = %q", id)
		}
		if string(raw) != "---\nname: x\n---\nbody\n" {
			t.Errorf("raw = %q", raw)
		}
		if int(opt.CallerUID) != os.Getuid() {
			t.Errorf("CallerUID = %d, want the peer's %d", opt.CallerUID, os.Getuid())
		}
		if !cfg.Push || cfg.Commit != nil || cfg.PersonalStore != want.PersonalStore {
			t.Errorf("cfg Push=%v Commit=%v store=%q, want push from the boundary and commit on", cfg.Push, cfg.Commit, cfg.PersonalStore)
		}
		// The service lock is held around the op.
		if _, err := os.Lstat(filepath.Join(cfg.PersonalStore, ".git", LockFile)); err != nil {
			t.Errorf("lock file: %v", err)
		}
		return write.Result{Outcome: "published", Path: "/s/x.md", Warning: "w", Reports: []string{"r"}, Reasons: []string{"dropped"}}, nil
	}
	code, stderr, reply := serve(t, []string{"serve", "personal"}, publishBody, env)
	if code != 0 || !called {
		t.Fatalf("exit = %d, called = %v, stderr = %q", code, called, stderr)
	}
	resp := decodeReply(t, reply)
	if resp.Outcome != "published" || resp.Path != "/s/x.md" || resp.Warning != "w" || len(resp.Reports) != 1 || resp.Reports[0] != "r" {
		t.Errorf("reply = %+v", resp)
	}
	info, err := os.Lstat(filepath.Join(want.PersonalStore, ".git", LockFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("lock mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestServeDispatchesIndex(t *testing.T) {
	env, cfg := fakeEnv(t)
	cfg.Profile, cfg.WorkStore = "work", checkout(t)
	var called bool
	env.Index = func(_ context.Context, _ config.Config, id route.StoreID, opt write.PublishOptions) (write.Result, error) {
		called = true
		if id != route.StoreWork || opt.CallerUID != 777 {
			t.Errorf("id = %q, CallerUID = %d", id, opt.CallerUID)
		}
		return write.Result{Outcome: "indexed", Path: "/w/MEMORY.md"}, nil
	}
	code, stderr, reply := serve(t, []string{"serve", "work"}, `{"v":1,"op":"index"}`, env)
	if code != 0 || !called {
		t.Fatalf("exit = %d, called = %v, stderr = %q", code, called, stderr)
	}
	if resp := decodeReply(t, reply); resp.Outcome != "indexed" || resp.Path != "/w/MEMORY.md" {
		t.Errorf("reply = %+v", resp)
	}
}

// refusalErr matches write.ErrRefusal the way write's own refusals do.
type refusalErr struct{}

func (refusalErr) Error() string        { return "a fact named x already exists" }
func (refusalErr) Is(target error) bool { return target == write.ErrRefusal }

func TestServeMapsOpErrors(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		refused     string
		failed      string
		wantExitOne bool
	}{
		{"refusal", refusalErr{}, "a fact named x already exists", "", true},
		{"wrapped refusal", errors.Join(errors.New("ctx"), refusalErr{}), "ctx\na fact named x already exists", "", true},
		{"failure", errors.New("secret scanner unavailable"), "", "secret scanner unavailable", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, _ := fakeEnv(t)
			env.Publish = func(context.Context, config.Config, route.StoreID, []byte, write.PublishOptions) (write.Result, error) {
				return write.Result{}, tt.err
			}
			code, _, reply := serve(t, []string{"serve", "personal"}, publishBody, env)
			if code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if resp := decodeReply(t, reply); resp.Refused != tt.refused || resp.Failed != tt.failed || resp.Outcome != "" {
				t.Errorf("reply = %+v, want refused %q failed %q", resp, tt.refused, tt.failed)
			}
		})
	}
}

func TestServeLockFailureIsAFailure(t *testing.T) {
	env, cfg := fakeEnv(t)
	cfg.PersonalStore = t.TempDir() // no .git
	code, _, reply := serve(t, []string{"serve", "personal"}, publishBody, env)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if resp := decodeReply(t, reply); !strings.Contains(resp.Failed, "store service lock") {
		t.Errorf("reply = %+v, want a lock failure", resp)
	}
}

func TestServeLockRefusesASymlink(t *testing.T) {
	env, cfg := fakeEnv(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(cfg.PersonalStore, ".git", LockFile)); err != nil {
		t.Fatal(err)
	}
	code, _, reply := serve(t, []string{"serve", "personal"}, publishBody, env)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if resp := decodeReply(t, reply); !strings.Contains(resp.Failed, "store service lock") {
		t.Errorf("reply = %+v, want a lock failure", resp)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("symlink target created: %v", err)
	}
}

// The reply is exactly one JSON object.
func TestServeReplyIsOneObject(t *testing.T) {
	env, _ := fakeEnv(t)
	_, _, reply := serve(t, []string{"serve", "personal"}, `{}`, env)
	var v map[string]any
	dec := json.NewDecoder(strings.NewReader(reply))
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 || v["refused"] == nil {
		t.Errorf("reply = %v, want {\"refused\":…}", v)
	}
}

// shortDeadline sets serveDeadline to d for the test.
func shortDeadline(t *testing.T, d time.Duration) {
	t.Helper()
	old := serveDeadline
	serveDeadline = d
	t.Cleanup(func() { serveDeadline = old })
}

// serveAsync runs Serve on server in the background and returns its exit
// code, failing the test if it does not return within limit.
func serveAsync(t *testing.T, server *os.File, env Env, limit time.Duration) (code int, stderr string, took time.Duration) {
	t.Helper()
	var errb bytes.Buffer
	done := make(chan int, 1)
	start := time.Now()
	go func() { done <- Serve(context.Background(), server, []string{"serve", "personal"}, &errb, env) }()
	select {
	case code = <-done:
	case <-time.After(limit):
		t.Fatalf("Serve did not return within %v", limit)
	}
	return code, errb.String(), time.Since(start)
}

// A peer that sends part of a request and never half-closes is refused at
// the deadline, and the server returns.
func TestServeRequestDeadline(t *testing.T) {
	shortDeadline(t, 300*time.Millisecond)
	env, _ := fakeEnv(t)
	server, client := socketPair(t)
	if _, err := client.WriteString(`{"v":1,`); err != nil {
		t.Fatal(err)
	}
	code, stderr, took := serveAsync(t, server, env, 5*time.Second)
	if code != 1 || took < 200*time.Millisecond {
		t.Errorf("exit = %d after %v, want 1 at the deadline", code, took)
	}
	_ = server.Close()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	resp := decodeReply(t, string(out))
	if !strings.HasPrefix(resp.Refused, "the request did not arrive within ") {
		t.Errorf("reply = %+v, want a refusal for the late request", resp)
	}
	if !strings.Contains(stderr, resp.Refused) {
		t.Errorf("stderr = %q, want the refusal logged", stderr)
	}
}

// A write that waits on another's lock fails as busy at the deadline,
// without running the op.
func TestServeBusyLock(t *testing.T) {
	shortDeadline(t, 300*time.Millisecond)
	env, cfg := fakeEnv(t)
	f, err := os.OpenFile(filepath.Join(cfg.PersonalStore, ".git", LockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	server, client := socketPair(t)
	send(t, client, publishBody)
	code, _, took := serveAsync(t, server, env, 5*time.Second)
	if code != 1 || took < 200*time.Millisecond {
		t.Errorf("exit = %d after %v, want 1 at the deadline", code, took)
	}
	_ = server.Close()
	out, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if resp := decodeReply(t, string(out)); resp.Failed != "the store is busy (another write holds its lock)" {
		t.Errorf("reply = %+v, want a busy failure", resp)
	}
}

package storesvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/config"
	"github.com/noamsto/hookyard/cmd/priors/internal/gate"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/write"
)

// LockFile is the service's lock, inside the checkout's .git: a file the
// store account owns at 0600, which the agent cannot open.
const LockFile = "priors-store.lock"

// serveDeadline bounds one connection, below the client's callTimeout so a
// reply is never later than the client waits.
var serveDeadline = 45 * time.Second

// lockRetry is the wait between tries for a held lock.
const lockRetry = 50 * time.Millisecond

// Env is the server's view of its process and its operations, injectable
// for tests.
type Env struct {
	// LoadTrust reads the trust file only; the service has no user config.
	LoadTrust func() (config.Config, error)
	UID, EUID func() int
	// PeerUID returns the uid of the process on the other end of conn, or
	// an error when conn is not a unix stream socket.
	PeerUID func(conn *os.File) (uint32, error)
	Publish func(ctx context.Context, cfg config.Config, id route.StoreID, raw []byte, opt write.PublishOptions) (write.Result, error)
	Index   func(ctx context.Context, cfg config.Config, id route.StoreID, opt write.PublishOptions) (write.Result, error)
}

// ProductionEnv is the real process: the trust file, the process uids, the
// socket's peer credentials, and write.Publish / write.IndexCheckout with the
// built-in rules and the pinned scanner.
func ProductionEnv() Env {
	return Env{
		LoadTrust: config.LoadTrust,
		UID:       os.Getuid,
		EUID:      os.Geteuid,
		PeerUID:   peerUID,
		Publish: func(ctx context.Context, cfg config.Config, id route.StoreID, raw []byte, opt write.PublishOptions) (write.Result, error) {
			d, err := deps()
			if err != nil {
				return write.Result{}, err
			}
			return write.Publish(ctx, cfg, id, raw, opt, d)
		},
		Index: func(ctx context.Context, cfg config.Config, id route.StoreID, opt write.PublishOptions) (write.Result, error) {
			d, err := deps()
			if err != nil {
				return write.Result{}, err
			}
			return write.IndexCheckout(ctx, cfg, id, opt, d)
		},
	}
}

// deps are the service's gates: the built-in rule set only (the user
// config's rules file is the caller's, not the store's) and the pinned
// scanner.
func deps() (write.Deps, error) {
	rules, err := gate.LoadRules("")
	if err != nil {
		return write.Deps{}, err
	}
	scanner, err := gate.PinnedScanner()
	if err != nil {
		return write.Deps{}, err
	}
	return write.Deps{Rules: rules, Scanner: scanner}, nil
}

// Serve runs one connection of `priors store serve <store>`: args are the
// words after `priors store`, and conn is the accepted connection (stdin
// under socket activation). Bad args exit 2 before anything is read. A
// refusal before the peer is known goes to stderr only, with exit 1; after
// that, the outcome is one JSON Response written to conn. It returns 0 when
// the op succeeded and 1 otherwise.
func Serve(ctx context.Context, conn *os.File, args []string, stderr io.Writer, env Env) int {
	name, err := ParseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "priors store: %v\n", err)
		return 2
	}
	id := route.StoreID(name)
	refuse := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "priors store serve %s: refused: %s\n", name, fmt.Sprintf(format, a...))
		return 1
	}

	cfg, err := env.LoadTrust()
	if err != nil {
		return refuse("%v", err)
	}
	if cfg.Boundary == nil {
		return refuse("the trust file has no [boundary] table")
	}
	want := int(cfg.Boundary.UID)
	if uid, euid := env.UID(), env.EUID(); uid != want || euid != want {
		return refuse("running as uid %d (euid %d), but the trust file's store_uid is %d", uid, euid, want)
	}
	path := cfg.PersonalStore
	if id == route.StoreWork {
		path = cfg.WorkStore
	}
	if path == "" {
		return refuse("the %s store is not configured in the trust file", name)
	}
	peer, err := env.PeerUID(conn)
	if err != nil {
		return refuse("connection: %v", err)
	}
	// FileConn dups the socket onto the runtime poller, where deadlines
	// work: one overall deadline, below the client's callTimeout, bounds the
	// request, the lock, the op and the reply, so no peer can pin the
	// service. The request, lock and op stop a tenth early, leaving the
	// reply time to report even a deadline.
	nc, err := net.FileConn(conn)
	if err != nil {
		return refuse("connection: %v", err)
	}
	defer func() { _ = nc.Close() }()
	start := time.Now()
	deadline, work := start.Add(serveDeadline), start.Add(serveDeadline-serveDeadline/10)
	if err := nc.SetDeadline(deadline); err != nil {
		return refuse("connection: %v", err)
	}
	if err := nc.SetReadDeadline(work); err != nil {
		return refuse("connection: %v", err)
	}
	ctx, cancel := context.WithDeadline(ctx, work)
	defer cancel()

	// The service's own settings: the trust file decides push, and a
	// service that exists to commit always commits.
	cfg.Push = cfg.Boundary.Push
	cfg.Commit = nil
	resp := handle(ctx, nc, cfg, id, path, peer, env)
	switch {
	case resp.Refused != "":
		_, _ = fmt.Fprintf(stderr, "priors store serve %s: refused for uid %d: %s\n", name, peer, resp.Refused)
	case resp.Failed != "":
		_, _ = fmt.Fprintf(stderr, "priors store serve %s: failed for uid %d: %s\n", name, peer, resp.Failed)
	}
	if err := json.NewEncoder(nc).Encode(resp); err != nil {
		_, _ = fmt.Fprintf(stderr, "priors store serve %s: writing the response: %v\n", name, err)
		return 1
	}
	if resp.Refused != "" || resp.Failed != "" {
		return 1
	}
	return 0
}

// handle reads the request, takes the service lock and runs the op, all
// before ctx's deadline.
func handle(ctx context.Context, conn io.Reader, cfg config.Config, id route.StoreID, path string, peer uint32, env Env) Response {
	req, err := DecodeRequest(conn)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return Response{Refused: fmt.Sprintf("the request did not arrive within %gs", (serveDeadline - serveDeadline/10).Seconds())}
	}
	if err != nil {
		return Response{Refused: err.Error()}
	}
	deadline, _ := ctx.Deadline()
	unlock, err := lockCheckout(path, deadline)
	if err != nil {
		return Response{Failed: err.Error()}
	}
	defer unlock()

	opt := write.PublishOptions{CallerUID: peer}
	var res write.Result
	switch req.Op {
	case OpPublish:
		res, err = env.Publish(ctx, cfg, id, []byte(req.Fact), opt)
	case OpIndex:
		res, err = env.Index(ctx, cfg, id, opt)
	default:
		// DecodeRequest admits only the ops above.
		err = fmt.Errorf("unknown op %q", req.Op)
	}
	switch {
	case errors.Is(err, write.ErrRefusal):
		return Response{Refused: err.Error()}
	case err != nil:
		return Response{Failed: err.Error()}
	}
	return Response{Outcome: res.Outcome, Path: res.Path, Warning: res.Warning, Reports: res.Reports}
}

// errBusy is a lock still held by another write at the deadline.
var errBusy = errors.New("the store is busy (another write holds its lock)")

// lockCheckout takes the service's exclusive flock in the physical
// checkout's .git, retrying until deadline. O_NOFOLLOW keeps a planted
// symlink from redirecting it.
func lockCheckout(checkout string, deadline time.Time) (unlock func(), err error) {
	physical, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		return nil, fmt.Errorf("store service lock: %w", err)
	}
	path := filepath.Join(physical, ".git", LockFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // path is the trust file's checkout plus a fixed name
	if err != nil {
		return nil, fmt.Errorf("store service lock: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits in an int
		switch {
		case err == nil:
			return func() { _ = f.Close() }, nil
		case !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR):
			_ = f.Close()
			return nil, fmt.Errorf("store service lock %s: %w", path, err)
		case !time.Now().Before(deadline):
			_ = f.Close()
			return nil, errBusy
		}
		time.Sleep(min(lockRetry, time.Until(deadline)))
	}
}

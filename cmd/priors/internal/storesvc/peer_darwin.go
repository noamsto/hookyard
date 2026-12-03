package storesvc

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// peerUID returns the uid of the process on the other end of f, which must
// be a connected unix stream socket.
func peerUID(f *os.File) (uint32, error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("not a unix socket: %w", err)
	}
	var uid uint32
	var opErr error
	if err := rc.Control(func(fd uintptr) {
		uid, opErr = peerUIDFd(int(fd)) //nolint:gosec // a file descriptor fits in an int
	}); err != nil {
		return 0, fmt.Errorf("not a unix socket: %w", err)
	}
	return uid, opErr
}

// xucredVersion is XUCRED_VERSION from <sys/ucred.h>, which x/sys/unix
// does not export.
const xucredVersion = 0

// peerUIDFd has no SO_DOMAIN to check on darwin; LOCAL_PEERCRED is a
// SOL_LOCAL option, which only a unix-domain socket answers.
func peerUIDFd(fd int) (uint32, error) {
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return 0, fmt.Errorf("not a unix socket: %w", err)
	}
	if typ != unix.SOCK_STREAM {
		return 0, errors.New("not a unix socket: not a stream socket")
	}
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, fmt.Errorf("not a unix socket: reading the peer credentials: %w", err)
	}
	if cred.Version != xucredVersion {
		return 0, fmt.Errorf("peer credentials: unknown xucred version %d", cred.Version)
	}
	return cred.Uid, nil
}

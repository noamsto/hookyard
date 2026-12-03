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

func peerUIDFd(fd int) (uint32, error) {
	domain, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_DOMAIN)
	if err != nil {
		return 0, fmt.Errorf("not a unix socket: %w", err)
	}
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return 0, fmt.Errorf("not a unix socket: %w", err)
	}
	if domain != unix.AF_UNIX || typ != unix.SOCK_STREAM {
		return 0, errors.New("not a unix socket: not a unix stream socket")
	}
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, fmt.Errorf("reading the peer credentials: %w", err)
	}
	return cred.Uid, nil
}

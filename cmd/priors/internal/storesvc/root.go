//go:build !priorstest

package storesvc

import "runtime"

// socketRoot is the directory holding the per-store sockets, compiled in.
func socketRoot() string { return rootFor(runtime.GOOS) }

// rootFor is the socket root on goos. darwin's sealed system volume has no
// /run, so it uses /var/run.
func rootFor(goos string) string {
	if goos == "darwin" {
		return "/var/run/priors-store"
	}
	return "/run/priors-store"
}

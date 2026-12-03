//go:build !priorstest

package storesvc

import "runtime"

// socketRoot is the directory holding the per-store sockets, compiled in.
func socketRoot() string { return rootFor(runtime.GOOS) }

// rootFor is the socket root on goos. darwin's sealed system volume has no
// /run, and /var/run is cleared at boot, with launchd loading the daemon
// before nix-darwin's activation could recreate a dir there, so it uses
// /var/db/priors-run.
func rootFor(goos string) string {
	if goos == "darwin" {
		return "/var/db/priors-run"
	}
	return "/run/priors-store"
}

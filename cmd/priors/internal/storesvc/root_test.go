//go:build !priorstest

package storesvc

import "testing"

func TestRootFor(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":  "/run/priors-store",
		"darwin": "/var/run/priors-store",
	} {
		if got := rootFor(goos); got != want {
			t.Errorf("rootFor(%q) = %q, want %q", goos, got, want)
		}
	}
}

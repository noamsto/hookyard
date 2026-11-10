//go:build priorstest

package storesvc

import "os"

// socketRoot is overridable only in priorstest builds, for the e2e tests.
func socketRoot() string { return os.Getenv("PRIORS_TEST_SOCKET_ROOT") }

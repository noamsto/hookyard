package main

import (
	"context"

	"github.com/noamsto/hookyard/cmd/priors/internal/config"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/storesvc"
)

// cmdStore is `priors store serve personal|work`: one connection of the
// store service, run by its socket unit as the store account with the
// connection on stdin.
func cmdStore(args []string, s streams) int {
	return storesvc.Serve(context.Background(), s.in, args, s.err, storesvc.ProductionEnv())
}

// storeIDFor is the trust file's id for the store, which names its service
// socket.
func storeIDFor(cfg config.Config, id route.StoreID) string {
	if id == route.StoreWork {
		return cfg.WorkStoreID
	}
	return cfg.PersonalStoreID
}

// refuseUnderBoundary refuses a command that writes a checkout but has no
// store service op yet. It reports whether it refused.
func refuseUnderBoundary(cfg config.Config, cmd string, s streams) bool {
	if cfg.Boundary == nil {
		return false
	}
	s.errf("refused: %s does not run through the store service yet (#284 follow-up); the checkout is owned by the store account\n", cmd)
	return true
}

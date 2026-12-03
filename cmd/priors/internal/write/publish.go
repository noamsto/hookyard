package write

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/noamsto/hookyard/cmd/priors/internal/atomicfile"
	"github.com/noamsto/hookyard/cmd/priors/internal/commit"
	"github.com/noamsto/hookyard/cmd/priors/internal/config"
	"github.com/noamsto/hookyard/cmd/priors/internal/fact"
	"github.com/noamsto/hookyard/cmd/priors/internal/gate"
	"github.com/noamsto/hookyard/cmd/priors/internal/lint"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/store"
)

// PublishOptions are the store service's facts about the request: CallerUID
// is the connecting peer's uid, recorded as the commit's Priors-Caller-Uid
// trailer.
type PublishOptions struct {
	CallerUID uint32
}

// Publish is the store service's side of a published add: it runs as the
// store account, which owns the checkout, on the finished fact bytes a
// client's Add sent it. It re-runs every gate that does not depend on the
// caller's session, then writes, indexes and commits.
//
// The fact must already be complete: confidence proposed, node_type memory
// and no flags. Publish refuses anything else and rewrites nothing, so the
// provenance, dates and confidence are the client's. The caller's local
// layer is not its concern; the duplicate check covers the checkout only.
//
// Publish takes no store.Lock: that lock lives in the caller's state dir.
// The caller (the store service) serialises Publish and IndexCheckout with
// its own lock.
func Publish(ctx context.Context, cfg config.Config, id route.StoreID, raw []byte, opt PublishOptions, d Deps) (Result, error) {
	if err := knownStore(id); err != nil {
		return Result{}, err
	}
	f, err := fact.Parse(raw)
	if err != nil {
		return Result{}, refused("not a fact: %v", err)
	}
	m := f.Metadata
	switch {
	case m.Confidence != "proposed":
		return Result{}, refused("the store service publishes only confidence: proposed facts, not %q", m.Confidence)
	case m.NodeType != "memory":
		return Result{}, refused("the store service publishes only node_type: memory facts, not %q", m.NodeType)
	case len(m.Flags) > 0:
		return Result{}, refused("the store service does not publish a fact with flags (%s)", strings.Join(m.Flags, ", "))
	}
	data, err := f.Marshal()
	if err != nil {
		return Result{}, err
	}

	if findings := lint.FactRules(store.Entry{Rel: f.Name + ".md", Fact: f, Raw: data}, d.Rules); len(findings) > 0 {
		return Result{}, refusal(findings)
	}
	ids, err := d.Scanner.ScanText(ctx, string(data))
	if err != nil {
		return Result{}, fmt.Errorf("secret scanner unavailable: %w", err)
	}
	if len(ids) > 0 {
		return Result{}, refused("secret scan matched: %s", strings.Join(ids, ", "))
	}
	if flags := append(gate.Content(string(data)), gate.Size(len(data))...); len(flags) > 0 {
		return Result{}, refused("would be flagged: %s", strings.Join(flags, ", "))
	}

	checkout, err := store.CheckoutRoot(ctx, cfg, id)
	if err != nil {
		return Result{}, err
	}
	if err := checkDuplicate([]store.Root{checkout}, f.Name); err != nil {
		return Result{}, err
	}
	path := checkout.PathFor(f, "")
	rel, err := filepath.Rel(checkout.Path, path)
	if err != nil {
		return Result{}, err
	}
	candidate := store.Entry{Root: checkout, Rel: filepath.ToSlash(rel), Fact: f, Raw: data}
	opts := lint.Options{Store: id, WorkOrgs: cfg.WorkOrgs, WorkNames: cfg.WorkNames(), Rules: d.Rules}
	if findings := lint.Candidate(ctx, checkout, candidate, opts); len(findings) > 0 {
		return Result{}, refusal(findings)
	}

	if err := checkWrite(checkout, filepath.Dir(path)); err != nil {
		return Result{}, err
	}
	if err := atomicfile.Write(path, data, 0o640); err != nil {
		return Result{}, err
	}
	_, reports, err := checkout.WriteIndex(d.Rules)
	if err == nil {
		err = restrictIndex(checkout)
	}
	if err != nil {
		_ = os.Remove(path)
		return Result{}, err
	}
	return Result{
		Outcome: "published",
		Path:    path,
		Store:   id,
		Reports: reports,
		Warning: commit.Checkout(ctx, cfg, checkout, d.Rules, d.Scanner, callerMessage("priors: add "+f.Name, opt)),
	}, nil
}

// IndexCheckout is the store service's index op: it regenerates the
// checkout's MEMORY.md and commits it when it changed. Path is the index
// when it changed and "" when it was already current. Like Publish, it takes
// no store.Lock; the caller serialises it.
func IndexCheckout(ctx context.Context, cfg config.Config, id route.StoreID, opt PublishOptions, d Deps) (Result, error) {
	if err := knownStore(id); err != nil {
		return Result{}, err
	}
	checkout, err := store.CheckoutRoot(ctx, cfg, id)
	if err != nil {
		return Result{}, err
	}
	changed, reports, err := checkout.WriteIndex(d.Rules)
	if err == nil {
		err = restrictIndex(checkout)
	}
	if err != nil {
		return Result{}, err
	}
	res := Result{Outcome: "indexed", Store: id, Reports: reports}
	if changed {
		res.Path = filepath.Join(checkout.Path, store.IndexFile)
		res.Warning = commit.Checkout(ctx, cfg, checkout, d.Rules, d.Scanner, callerMessage("priors: regenerate index", opt))
	}
	return res, nil
}

// knownStore refuses an id that names no store: store.CheckoutRoot reads
// any id other than work as the personal store.
func knownStore(id route.StoreID) error {
	if id != route.StorePersonal && id != route.StoreWork {
		return refused("unknown store %q", id)
	}
	return nil
}

func callerMessage(subject string, opt PublishOptions) string {
	return fmt.Sprintf("%s\n\nPriors-Caller-Uid: %d", subject, opt.CallerUID)
}

// restrictIndex sets the index to 0640: WriteIndex writes 0644, and the
// store's files give nothing to others.
func restrictIndex(r store.Root) error {
	return os.Chmod(filepath.Join(r.Path, store.IndexFile), 0o640) //nolint:gosec // group read for the owner, nothing for others (design §3)
}

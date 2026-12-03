// Package write is priors' write path: a fact is completed, checked, routed,
// gated and written to a store checkout, its local layer or the quarantine,
// and a published fact's checkout is committed.
package write

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/atomicfile"
	"github.com/noamsto/hookyard/cmd/priors/internal/commit"
	"github.com/noamsto/hookyard/cmd/priors/internal/config"
	"github.com/noamsto/hookyard/cmd/priors/internal/fact"
	"github.com/noamsto/hookyard/cmd/priors/internal/gate"
	"github.com/noamsto/hookyard/cmd/priors/internal/lint"
	"github.com/noamsto/hookyard/cmd/priors/internal/review"
	"github.com/noamsto/hookyard/cmd/priors/internal/route"
	"github.com/noamsto/hookyard/cmd/priors/internal/store"
)

// Request is one fact to add and who is adding it. Session is where the
// session runs; SessionID, Engine and Host become the fact's provenance.
// External marks a session that ingested external content; IdentityConflict
// marks an asserted session identity the caller could not corroborate.
//
// Imported marks a fact copied from an engine's native memory (§4.9): its
// provenance, source, engines and modified are the importer's, and verified
// stays null, since a migrated fact is not freshly verified. Pending names
// facts the same batch is about to write, which a wiki-link may name before
// they land. DryRun runs every check and reports where the fact would land,
// writing nothing. NoCommit leaves a published fact uncommitted, for a caller
// that commits a whole batch once.
type Request struct {
	Fact                    fact.Fact
	Session                 route.Session
	SessionID, Engine, Host string
	External                bool
	IdentityConflict        bool
	Imported                bool
	Pending                 []string
	DryRun                  bool
	NoCommit                bool
}

// Result says where the fact landed. Outcome is "published", "flagged" or
// "quarantined"; Path is the fact file. Reasons are the flag reasons, led by
// the quarantine's reason for a quarantined fact. Warning is the
// commit.Checkout report: "" on a clean commit+push (or nothing to do), or a
// note describing a commit/push failure or paths outside the fact layout that
// were left uncommitted. Reports are the index regeneration's, naming each
// file it skipped or kept out.
type Result struct {
	Outcome, Path string
	Store         route.StoreID
	Reasons       []string
	Warning       string
	Reports       []string
}

// Deps are the write path's collaborators. Publish hands a published fact's
// final bytes to the store service when the trust file's [boundary] is on,
// since the checkout then belongs to the store account; it returns the
// service's path, index reports and commit warning.
type Deps struct {
	Rules   gate.Rules
	Scanner gate.Scanner
	Now     func() time.Time
	Publish func(ctx context.Context, id route.StoreID, raw []byte) (path string, reports []string, warning string, err error)
}

// ErrRefusal marks an error that is the write path's own decision not to
// write the fact: a lint finding, a secret match, a name already taken or a
// destination it will not write through. Any other error is a failure of the
// machinery (the scanner, a lock, a write), which a retry may clear.
var ErrRefusal = errors.New("refused")

type refusalError struct{ msg string }

func (e refusalError) Error() string        { return e.msg }
func (e refusalError) Is(target error) bool { return target == ErrRefusal }

func refused(format string, a ...any) error {
	return refusalError{msg: fmt.Sprintf(format, a...)}
}

// Add writes req's fact under the destination store's lock. A non-nil error
// is a refusal (see ErrRefusal) or a failed write, and leaves nothing written.
func Add(ctx context.Context, cfg config.Config, req Request, d Deps) (Result, error) {
	return add(ctx, cfg, req, d, true)
}

// AddLocked is Add for a caller that already holds the lock of the store the
// fact routes to (store.Lock, named for the store), such as a batch that
// writes many facts and commits them under one hold. Taking the lock again
// would deadlock.
func AddLocked(ctx context.Context, cfg config.Config, req Request, d Deps) (Result, error) {
	return add(ctx, cfg, req, d, false)
}

func add(ctx context.Context, cfg config.Config, req Request, d Deps, lock bool) (Result, error) {
	f := complete(req, d.Now())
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

	dest := route.WriteDest(req.Session, cfg)
	learned := req.Session.Repo
	lockName := string(dest.Store)
	if dest.Quarantine {
		lockName = "quarantine"
	}
	if lock {
		unlock, err := store.Lock(cfg, lockName)
		if err != nil {
			return Result{}, err
		}
		defer unlock()
	}

	var checkout store.Root
	roots := []store.Root{store.QuarantineRoot(cfg)}
	if !dest.Quarantine {
		if checkout, err = store.CheckoutRoot(ctx, cfg, dest.Store); err != nil {
			return Result{}, err
		}
		roots = []store.Root{checkout, store.LocalRoot(cfg, dest.Store)}
	}
	if err := checkDuplicate(roots, f.Name); err != nil {
		return Result{}, err
	}
	if !dest.Quarantine {
		rel, err := filepath.Rel(checkout.Path, checkout.PathFor(f, ""))
		if err != nil {
			return Result{}, err
		}
		candidate := store.Entry{Root: checkout, Rel: filepath.ToSlash(rel), Fact: f, Raw: data}
		opts := lint.Options{Store: dest.Store, WorkOrgs: cfg.WorkOrgs, WorkNames: cfg.WorkNames(), Rules: d.Rules, Pending: req.Pending}
		if findings := lint.Candidate(ctx, checkout, candidate, opts); len(findings) > 0 {
			return Result{}, refusal(findings)
		}
	}

	flags := gate.Provenance(cfg.RecordDir(), cfg.ProvenanceDir(), req.SessionID, req.External)
	if req.Imported && !gate.ImperativeCommand(f.Description+"\n"+f.Body) {
		flags = slices.DeleteFunc(flags, func(r string) bool { return r == "provenance:shell" })
	}
	if req.IdentityConflict {
		flags = append(flags, "provenance:asserted-identity")
	}
	flags = append(flags, gate.Content(string(data))...)
	flags = append(flags, gate.Size(len(data))...)

	res := Result{Store: dest.Store}
	var root store.Root
	switch {
	case dest.Quarantine:
		root = store.QuarantineRoot(cfg)
		res.Path = root.PathFor(f, learned)
		res.Outcome = "quarantined"
		res.Reasons = append([]string{dest.Why}, flags...)
		f.Metadata.Flags = flags
	case len(flags) > 0:
		root = store.LocalRoot(cfg, dest.Store)
		res.Path = root.PathFor(f, learned)
		res.Outcome = "flagged"
		res.Reasons = flags
		f.Metadata.Flags = flags
	default:
		root = checkout
		res.Path = root.PathFor(f, "")
		res.Outcome = "published"
	}
	if err := checkWrite(root, filepath.Dir(res.Path)); err != nil {
		return Result{}, err
	}
	if req.DryRun {
		return res, nil
	}
	if data, err = f.Marshal(); err != nil {
		return Result{}, err
	}
	if res.Outcome == "published" && cfg.Boundary != nil {
		if d.Publish == nil {
			return Result{}, refused("the checkout belongs to the store account; publishing goes through the store service")
		}
		if res.Path, res.Reports, res.Warning, err = d.Publish(ctx, dest.Store, data); err != nil {
			return Result{}, err
		}
		return res, nil
	}
	if err := atomicfile.Write(res.Path, data, 0o644); err != nil {
		return Result{}, err
	}
	_, reports, err := root.WriteIndex(d.Rules)
	if err != nil {
		_ = os.Remove(res.Path)
		return Result{}, err
	}
	res.Reports = reports

	switch {
	case res.Outcome == "published" && !req.NoCommit:
		res.Warning = commit.Checkout(ctx, cfg, root, d.Rules, d.Scanner, "priors: add "+f.Name)
	case res.Outcome == "flagged":
		if err := review.MarkPending(cfg, dest.Store, f.Name); err != nil {
			res.Warning = "review queue: " + err.Error()
		}
	}
	return res, nil
}

// complete fills the fields add owns. Flags are cleared because only the
// gates below may set them.
func complete(req Request, now time.Time) fact.Fact {
	f := req.Fact
	m := &f.Metadata
	m.NodeType = "memory"
	m.Confidence = "proposed"
	m.Flags = nil
	today := now.Format(time.DateOnly)
	if m.ValidFrom == "" {
		m.ValidFrom = today
	}
	if req.Imported {
		return f
	}
	if m.Verified == "" {
		m.Verified = today
	}
	m.Modified = now.UTC().Format("2006-01-02T15:04:05.000Z07:00")
	m.Provenance = &fact.Provenance{Engine: req.Engine, Session: req.SessionID, Host: req.Host}
	m.OriginSessionID = req.SessionID
	if len(m.Engines) == 0 && req.Engine != "" && req.Engine != "unknown" {
		m.Engines = []string{req.Engine}
	}
	return f
}

func refusal(findings []lint.Finding) error {
	msgs := make([]string, len(findings))
	for i, f := range findings {
		msgs[i] = f.String()
	}
	return refusalError{msg: strings.Join(msgs, "; ")}
}

// checkWrite is root.CheckWrite with its error sorted: a filesystem error is
// the machinery failing, which a retry may clear; the rest are the store's
// policy messages, and so refusals.
func checkWrite(root store.Root, dir string) error {
	err := root.CheckWrite(dir)
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*fs.PathError](err); ok {
		return err
	}
	return refusalError{msg: err.Error()}
}

// checkDuplicate refuses a name the destination already holds. A store's
// checkout and its local layer share one namespace, since a flagged fact is
// published under its name once reviewed.
func checkDuplicate(roots []store.Root, name string) error {
	for _, r := range roots {
		if e, ok := r.FindByName(name); ok {
			return refused("a fact named %q already exists at %s", name, filepath.Join(r.Path, filepath.FromSlash(e.Rel)))
		}
	}
	return nil
}

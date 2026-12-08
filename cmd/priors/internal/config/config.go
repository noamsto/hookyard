// Package config loads priors' TOML config and resolves the directories it
// leaves to defaults.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

type Config struct {
	// Read from the trust file only; a user config naming any of them is an
	// error.
	Profile      string   `toml:"-"`
	WorkOrgs     []string `toml:"-"`
	PersonalOrgs []string `toml:"-"`
	// PersonalStoreID and WorkStoreID are the trust file's store ids; they are
	// not route.StoreID kinds.
	PersonalStoreID string `toml:"-"`
	WorkStoreID     string `toml:"-"`
	// The stores' checkout paths and pinned remotes, also from the trust file;
	// an empty remote pins none.
	PersonalStore  string `toml:"-"`
	WorkStore      string `toml:"-"`
	PersonalRemote string `toml:"-"`
	WorkRemote     string `toml:"-"`
	// Boundary is the trust file's optional [boundary] table; nil when absent.
	Boundary *Boundary `toml:"-"`

	StateDir    string `toml:"state_dir"`
	EventRecord string `toml:"event_record"`
	Rules       string `toml:"rules"`
	SSHConfig   string `toml:"ssh_config"`
	// Commit is a pointer so that unset means true.
	Commit *bool `toml:"commit"`
	Push   bool  `toml:"push"`

	// workNames is the trust file's floor plus the user config's additions; read
	// through WorkNames.
	workNames []string

	// defaultState is the resolved default state dir, set by Load when
	// state_dir is unset.
	defaultState string
	// fsys is the file system the trust file was read through.
	fsys StatFS
}

// FS is the file system the trust file was read through, for walking other
// root-owned paths the same way; the real one on a zero Config.
func (c Config) FS() StatFS {
	if c.fsys == nil {
		return osFS{}
	}
	return c.fsys
}

// DefaultPath is where the config lives when --config is not given.
func DefaultPath() string {
	if p := os.Getenv("PRIORS_CONFIG"); p != "" {
		return p
	}
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "priors", "config.toml")
	}
	return filepath.Join(homeDir(), ".config", "priors", "config.toml")
}

// Load reads the trust file, then validates the user config at path. A typo'd
// key is an error, not a silently ignored setting.
func Load(path string) (Config, error) {
	trustPath, fsys := trustSource()
	return load(path, trustPath, fsys)
}

// ErrNoTrust marks a load that failed because the trust file does not exist.
var ErrNoTrust = errors.New("absent")

// LoadPaths is Load for a caller that needs only where the dirs are, so an
// agent cannot hide them: a missing user config loads as the defaults, and a
// .git planted above the state dir is not refused.
func LoadPaths(path string) (Config, error) {
	trustPath, fsys := trustSource()
	return loadWith(path, trustPath, fsys, true)
}

func load(path, trustPath string, fsys StatFS) (Config, error) {
	return loadWith(path, trustPath, fsys, false)
}

// LoadTrust reads only the trust file, never the user config, so a job with no
// user home sees the same trust-derived fields Load does. Store paths are as
// the trust file states them, not resolved or checked.
func LoadTrust() (Config, error) {
	trustPath, fsys := trustSource()
	return loadTrust(trustPath, fsys)
}

func loadTrust(trustPath string, fsys StatFS) (Config, error) {
	t, err := loadTrustFile(trustPath, fsys)
	if err != nil {
		return Config{}, err
	}
	var c Config
	c.applyTrust(t, fsys)
	return c, nil
}

func loadTrustFile(trustPath string, fsys StatFS) (trust, error) {
	t, err := readTrust(fsys, trustPath)
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("%w: %w", ErrNoTrust, err)
	}
	if err != nil {
		return trust{}, fmt.Errorf("trust file %s: %w", trustPath, err)
	}
	return t, nil
}

// Boundary turns the store boundary on: UID is the store account's uid, and
// Push says the store service pushes after each commit.
type Boundary struct {
	UID  uint32
	Push bool
}

// applyTrust fills every field the trust file decides. workNames is the trust
// floor; loadWith unions the user's additions on top.
func (c *Config) applyTrust(t trust, fsys StatFS) {
	if b := t.Boundary; b != nil {
		c.Boundary = &Boundary{UID: uint32(*b.StoreUID), Push: b.Push} //nolint:gosec // readTrust bounded it to 1..maxStoreUID
	}
	c.Profile, c.WorkOrgs, c.PersonalOrgs = t.Profile, t.WorkOrgs, t.PersonalOrgs
	c.workNames = t.WorkNames
	c.fsys = fsys
	c.PersonalStoreID, c.PersonalStore, c.PersonalRemote = t.Stores.Personal.ID, t.Stores.Personal.Path, t.Stores.Personal.Remote
	if w := t.Stores.Work; w != nil {
		c.WorkStoreID, c.WorkStore, c.WorkRemote = w.ID, w.Path, w.Remote
	}
}

func loadWith(path, trustPath string, fsys StatFS, pathsOnly bool) (Config, error) {
	t, err := loadTrustFile(trustPath, fsys)
	if err != nil {
		return Config{}, err
	}
	var u struct {
		Config
		WorkNames []string `toml:"work_names"`
	}
	md, err := toml.DecodeFile(path, &u)
	if pathsOnly && errors.Is(err, fs.ErrNotExist) {
		md, err = toml.Decode("", &u)
	}
	if err != nil {
		return Config{}, err
	}
	if md.IsDefined("scanner") {
		return Config{}, fmt.Errorf("%s: scanner is no longer a config key: the secret scanner is pinned at build time", path)
	}
	for _, k := range []string{"profile", "work_orgs", "personal_orgs", "trust_root", "stores", "attest_keys", "boundary", "personal_store", "work_store"} {
		if md.IsDefined(k) {
			return Config{}, fmt.Errorf("%s: %s is read from the trust file %s, not the user config", path, k, trustPath)
		}
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return Config{}, fmt.Errorf("%s: unknown keys: %s", path, strings.Join(keys, ", "))
	}
	c := u.Config
	c.applyTrust(t, fsys)
	c.workNames = unionNames(t.WorkNames, u.WorkNames)
	for _, p := range []*string{&c.StateDir, &c.EventRecord, &c.Rules, &c.SSHConfig} {
		if *p, err = expandHome(*p); err != nil {
			return Config{}, err
		}
	}
	if err := c.resolveDirs(trustPath, path); err != nil {
		return Config{}, err
	}
	if err := c.checkDirs(trustPath, path, pathsOnly); err != nil {
		return Config{}, err
	}
	return c, nil
}

// WorkNames is the work-name list every scan uses: the trust file's floor plus
// the user config's additions, which cannot remove a floor name.
func (c Config) WorkNames() []string { return slices.Clone(c.workNames) }

func unionNames(floor, extra []string) []string {
	out := slices.Clone(floor)
	for _, n := range extra {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// resolveDirs replaces each absolute store and state path with its real one,
// so that a symlinked store reads like the directory it points at and the
// nesting check sees through symlinks. A relative path is left for checkDirs
// to reject. An error is prefixed with the file its path came from: the trust
// file for a store, the user config for a state dir.
func (c *Config) resolveDirs(trustPath, path string) error {
	if c.StateDir == "" {
		c.defaultState = stateHome("priors")
	}
	for _, d := range []struct {
		src, key string
		p        *string
	}{
		{trustPath, "stores.personal.path", &c.PersonalStore},
		{trustPath, "stores.work.path", &c.WorkStore},
		{path, "state_dir", &c.StateDir},
		{path, "the default state dir", &c.defaultState},
	} {
		if !filepath.IsAbs(*d.p) {
			continue
		}
		resolved, err := ResolveDir(*d.p)
		if err != nil {
			return fmt.Errorf("%s: %s: %w", d.src, d.key, err)
		}
		*d.p = resolved
	}
	return nil
}

// ResolveDir is p with every symlink resolved. When p does not exist yet, its
// longest existing ancestor is resolved and the rest appended. A dangling
// symlink on the way is an error: the directory it names cannot be told.
func ResolveDir(p string) (string, error) {
	var rest []string
	for cur := filepath.Clean(p); ; cur = filepath.Dir(cur) {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", fmt.Errorf("%s is a dangling symlink", cur)
		}
		if filepath.Dir(cur) == cur {
			return "", err
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
	}
}

// checkDirs requires an absolute state path and keeps the stores and state dir
// apart: a store nested in another, or in the state dir, would publish one
// layer's files through another's checkout. Unless pathsOnly, it also refuses
// a state dir inside a git work tree. An error is prefixed with the trust file
// when it names only stores, else with the user config.
func (c Config) checkDirs(trustPath, path string, pathsOnly bool) error {
	type dir struct{ src, key, path string }
	dirs := []dir{{trustPath, "stores.personal.path", c.PersonalStore}}
	if c.WorkStore != "" {
		dirs = append(dirs, dir{trustPath, "stores.work.path", c.WorkStore})
	}
	stateKey := "state_dir"
	if c.StateDir == "" {
		stateKey = "the default state dir"
	}
	if !filepath.IsAbs(c.State()) {
		return fmt.Errorf("%s: %s must be an absolute path, got %q", path, stateKey, c.State())
	}
	dirs = append(dirs, dir{path, stateKey, c.State()})
	for i, a := range dirs {
		for _, b := range dirs[i+1:] {
			if within(a.path, b.path) || within(b.path, a.path) {
				src := path
				if a.src == b.src {
					src = a.src
				}
				return fmt.Errorf("%s: %s (%s) and %s (%s) must not be the same or nested", src, a.key, a.path, b.key, b.path)
			}
		}
	}
	if pathsOnly {
		return nil
	}
	if err := RefuseWorkTree(c.State()); err != nil {
		return fmt.Errorf("%s: %s: %w", path, stateKey, err)
	}
	return nil
}

// RefuseWorkTree errors when dir is inside a git work tree. Load checks the
// state dir once; a writer re-checks the layer dir it is about to write,
// since a .git or symlink can appear below the state dir afterwards. The error
// names the .git entry it found, and calls out a dir with no HEAD as a stray
// entry a user can remove. The refusal itself never depends on that read.
func RefuseWorkTree(dir string) error {
	gitPath, err := gitEntry(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	if gitPath != "" {
		found := gitPath
		if strayGitEntry(gitPath) {
			found = fmt.Sprintf("%s exists but is not a git repository (no HEAD); remove it if it is stray", gitPath)
		}
		return fmt.Errorf("%s is inside the git work tree at %s (%s): the quarantine and local layers must stay off any checkout", dir, filepath.Dir(gitPath), found)
	}
	return nil
}

// strayGitEntry reports whether the .git entry at gitPath is a directory
// without a HEAD file: a checkout always has one, so such a dir is very likely
// a stray leftover. The entry is followed (os.Stat), so a symlink that resolves
// to a dir counts. Only a plain stat is used, never git, whose env and config an
// agent can set. A non-dir entry (a linked worktree's gitfile) and any stat
// error other than absence report false, so the caller still refuses.
func strayGitEntry(gitPath string) bool {
	fi, err := os.Stat(gitPath)
	if err != nil || !fi.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(gitPath, "HEAD"))
	return errors.Is(err, fs.ErrNotExist)
}

// gitEntry returns the path of the nearest .git entry at or above p (a repo's
// dir, a linked worktree's gitfile, or a symlink), or "" if none; the work tree
// root is its parent. It walks rather than running git, whose env and config an
// agent can set. An Lstat error other than absence is returned so the caller
// fails closed.
func gitEntry(p string) (string, error) {
	for dir := p; ; dir = filepath.Dir(dir) {
		gitPath := filepath.Join(dir, ".git")
		_, err := os.Lstat(gitPath)
		if err == nil {
			return gitPath, nil
		}
		// ENOTDIR: a regular file at an ancestor cannot hold a .git.
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", err
		}
		if filepath.Dir(dir) == dir {
			return "", nil
		}
	}
}

// within reports whether p is dir or lies under it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(rel)
}

// State is where priors keeps its local layer, quarantine, locks and
// provenance markers. Every path under it, and any guard over it, derives from
// the functions below so all of them see the same resolved directory.
func (c Config) State() string {
	if c.StateDir != "" {
		return c.StateDir
	}
	if c.defaultState != "" {
		return c.defaultState
	}
	return stateHome("priors")
}

// QuarantineDir holds quarantined facts.
func (c Config) QuarantineDir() string { return filepath.Join(c.State(), "quarantine") }

// LocalDir holds the local layer of store id.
func (c Config) LocalDir(id string) string { return filepath.Join(c.State(), "local", id) }

// LockDir holds the writers' flock files.
func (c Config) LockDir() string { return filepath.Join(c.State(), "locks") }

// ProvenanceDir holds gate 2's per-session shell markers.
func (c Config) ProvenanceDir() string { return filepath.Join(c.State(), "provenance") }

// ReviewDir holds store id's pending review markers, one empty file per fact.
func (c Config) ReviewDir(id string) string { return filepath.Join(c.State(), "review", id, "pending") }

// RecordDir is hookyard's state directory, following hookyard's own chain so
// priors finds the records hookyard wrote; the records sit under stream/.
func (c Config) RecordDir() string {
	if c.EventRecord != "" {
		return c.EventRecord
	}
	if d := os.Getenv("HOOKYARD_STATE_DIR"); d != "" {
		return d
	}
	return stateHome("hookyard")
}

func (c Config) CommitEnabled() bool {
	return c.Commit == nil || *c.Commit
}

// WorkPresent reports whether this host is a work host with a work clone to
// read and write.
func (c Config) WorkPresent() bool {
	if c.Profile != "work" {
		return false
	}
	info, err := os.Stat(c.WorkStore)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func stateHome(name string) string {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, name)
	}
	return filepath.Join(homeDir(), ".local", "state", name)
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

func expandHome(p string) (string, error) {
	rest, ok := strings.CutPrefix(p, "~/")
	if !ok {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, rest), nil
}

func normalizeOrgs(field string, orgs []string) ([]string, error) {
	if len(orgs) == 0 {
		return nil, nil
	}
	out := make([]string, len(orgs))
	for i, o := range orgs {
		host, owner, ok := strings.Cut(o, "/")
		if !ok || host == "" || owner == "" || strings.Contains(owner, "/") {
			return nil, fmt.Errorf("%s: %q must be host/owner", field, o)
		}
		out[i] = strings.ToLower(o)
	}
	return out, nil
}

package guard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Boundary declares the filesystem boundary: the store account's uid, which
// owns every checkout so the kernel refuses the caller's writes there.
type Boundary struct{ UID uint32 }

// walkBudget bounds the entries detection checks in one checkout outside
// .git/objects, and objectBudget the files and symlinks under it.
var (
	walkBudget   = 20000
	objectBudget = 1 << 17
)

// probe is what detection asks the filesystem.
type probe interface {
	// owner is p's owner, not following a symlink, and whether p is a dir.
	owner(p string) (uid uint32, isDir bool, err error)
	// writable reports that the calling process may write p.
	writable(p string) bool
	euid() uint32
}

// osProbe asks the kernel.
type osProbe struct{}

func (osProbe) owner(p string) (uint32, bool, error) {
	var st syscall.Stat_t
	if err := syscall.Lstat(p, &st); err != nil {
		return 0, false, err
	}
	return st.Uid, st.Mode&syscall.S_IFMT == syscall.S_IFDIR, nil
}

func (osProbe) writable(p string) bool {
	return syscall.Access(p, 2) == nil // W_OK
}

func (osProbe) euid() uint32 {
	return uint32(os.Geteuid()) //nolint:gosec // a uid fits in 32 bits
}

// kernelState is detection's result: whether the boundary holds, and why not.
type kernelState struct {
	holds bool
	why   string
}

// boundaryHolds reports whether the filesystem boundary is in place: the
// switch is on and every checkout passes checkStore. It runs detection once
// per guard, and not at all with the switch off.
func (g *Guard) boundaryHolds() (bool, string) {
	if g.boundary == nil {
		return false, ""
	}
	g.kernelOnce.Do(func() {
		g.kernel = g.detect()
	})
	return g.kernel.holds, g.kernel.why
}

func (g *Guard) detect() kernelState {
	if len(g.checkouts) == 0 {
		return kernelState{why: "no store is configured"}
	}
	for _, s := range g.checkouts {
		if err := checkStore(g.probe, s, g.boundary.UID); err != nil {
			return kernelState{why: err.Error()}
		}
	}
	return kernelState{holds: true}
}

// checkEntry requires path to be neither writable by the caller nor owned by
// it, since an owner can chmod its way back to writable.
func checkEntry(p probe, path string) error {
	if p.writable(path) {
		return fmt.Errorf("%s is writable", path)
	}
	uid, _, err := p.owner(path)
	if err != nil {
		return fmt.Errorf("%s cannot be read: %w", path, err)
	}
	if me := p.euid(); uid == me {
		return fmt.Errorf("%s is owned by uid %d (the caller)", path, uid)
	}
	return nil
}

// checkStore checks one checkout: every ancestor of its path as written and
// as resolved, the resolved root, owned by uid, and a walk of the root.
func checkStore(p probe, store string, uid uint32) error {
	clean := filepath.Clean(store)
	if !filepath.IsAbs(clean) {
		return fmt.Errorf("%s is not an absolute path", store)
	}
	res, ok := physical(clean)
	if !ok {
		return fmt.Errorf("%s cannot be resolved", store)
	}
	seen := map[string]bool{}
	for _, form := range []string{clean, res} {
		for _, a := range ancestors(form) {
			if seen[a] {
				continue
			}
			seen[a] = true
			if err := checkEntry(p, a); err != nil {
				return err
			}
		}
	}
	owner, isDir, err := p.owner(res)
	switch {
	case err != nil:
		return fmt.Errorf("%s cannot be read: %w", res, err)
	case !isDir:
		return fmt.Errorf("%s is not a directory", res)
	case owner != uid:
		return fmt.Errorf("%s is owned by uid %d, not the store account's uid %d", res, owner, uid)
	}
	// A gitfile or a symlink at .git would point git at a dir outside the
	// checkout, which the walk never checks.
	gitDir := filepath.Join(res, ".git")
	if _, gitIsDir, err := p.owner(gitDir); err != nil {
		return fmt.Errorf("%s cannot be read: %w", gitDir, err)
	} else if !gitIsDir {
		return fmt.Errorf("%s is not a directory", gitDir)
	}
	return walk(p, res)
}

// ancestors are the dirs holding p, from / down to its parent.
func ancestors(p string) []string {
	var out []string
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		out = append(out, d)
		if d == filepath.Dir(d) {
			break
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

var (
	errWalkBudget   = errors.New("over the walk budget")
	errObjectBudget = errors.New("over the object budget")
)

// walk checks every dir, regular file and symlink under root, without
// descending into a symlinked dir. Files and symlinks under .git/objects
// count against objectBudget, everything else against walkBudget. A symlink
// is checked too: writable follows it to its target, git's view, while the
// owner rule asks for the link itself.
func walk(p probe, root string) error {
	entries, objects := walkBudget, objectBudget
	objDir := filepath.Join(root, ".git", "objects") + string(filepath.Separator)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%s cannot be walked: %w", path, err)
		}
		switch t := d.Type(); {
		case d.IsDir():
		case t.IsRegular(), t&fs.ModeSymlink != 0:
			if strings.HasPrefix(path, objDir) {
				if objects == 0 {
					return errObjectBudget
				}
				objects--
				return checkEntry(p, path)
			}
		default:
			return nil
		}
		if entries == 0 {
			return errWalkBudget
		}
		entries--
		return checkEntry(p, path)
	})
	switch {
	case errors.Is(err, errWalkBudget):
		return fmt.Errorf("%s holds more than %d entries outside .git/objects", root, walkBudget)
	case errors.Is(err, errObjectBudget):
		return fmt.Errorf("%s holds more than %d files under .git/objects (git gc packs them)", root, objectBudget)
	}
	return err
}

package task

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var (
	ErrInvalidRoot        = errors.New("invalid root")
	ErrConfigInvalid      = errors.New("invalid config")
	ErrPathEscape         = errors.New("path escapes root")
	ErrNotDirectory       = errors.New("component is not a directory")
	ErrSymlinkEncountered = errors.New("symlink component")
	ErrBudgetExhausted    = errors.New("hop budget exhausted")
	ErrSegmentLimit       = errors.New("segment limit reached")
	ErrInodeMismatch      = errors.New("inode mismatch")
	ErrPathGone           = errors.New("path gone")
)

// Ino is a filesystem inode number.
type Ino uint64

// Fingerprint identifies a directory by device and inode.
type Fingerprint struct {
	Dev uint64
	Ino Ino
}

// Hop is one resolved directory in the walk.
type Hop struct {
	Name string
	Dev  uint64
	Ino  Ino
}

// PathWalk is an immutable result of walking one path under the root.
type PathWalk struct {
	Root   string
	Parts  []string
	Hops   []Hop
	Budget int
	Finger Fingerprint
	Final  bool
}

// Config tunes the walker.
type Config struct {
	Root        string
	MaxSegments int
	MaxHops     int
	RetryBudget int
}

// Walker resolves paths one component at a time without following links.
type Walker struct {
	cfg Config
}

// NewWalker builds a walker rooted at the configured directory.
func NewWalker(cfg Config) *Walker {
	if cfg.Root != "" {
		if abs, err := filepath.Abs(cfg.Root); err == nil {
			cfg.Root = abs
		}
	}
	return &Walker{cfg: cfg}
}

// Walk resolves a path relative to the root.
func (w *Walker) Walk(path string) (PathWalk, error) {
	if err := w.validateConfig(); err != nil {
		return PathWalk{}, err
	}

	parts, err := splitWalkPath(path)
	if err != nil {
		return PathWalk{}, err
	}
	if len(parts) > w.cfg.MaxSegments {
		return PathWalk{}, ErrSegmentLimit
	}
	if len(parts) > w.cfg.MaxHops {
		return PathWalk{}, ErrBudgetExhausted
	}

	budget := w.cfg.RetryBudget
	for {
		result, retry, err := w.walkAttempt(parts)
		if err != nil {
			return PathWalk{}, err
		}
		if !retry {
			result.Budget = budget
			return result, nil
		}
		if budget == 0 {
			return PathWalk{}, ErrBudgetExhausted
		}
		budget--
	}
}

// Step appends exactly one component to an existing walk. A component is
// counted only after it resolves to a real directory; symlinks are never
// followed or counted by Step or Walk.
func (w *Walker) Step(cur PathWalk, name string) (PathWalk, error) {
	if err := w.validateConfig(); err != nil {
		return PathWalk{}, err
	}
	if !validComponent(name) {
		return PathWalk{}, ErrSegmentLimit
	}
	if name == ".." {
		return PathWalk{}, ErrPathEscape
	}
	if len(cur.Parts)+1 > w.cfg.MaxSegments {
		return PathWalk{}, ErrSegmentLimit
	}
	if len(cur.Hops)+1 > w.cfg.MaxHops {
		return PathWalk{}, ErrBudgetExhausted
	}

	retries := cur.Budget
	for {
		parentFD, retry, err := w.openExisting(cur)
		if err != nil {
			return PathWalk{}, err
		}
		if retry {
			if retries == 0 {
				return PathWalk{}, ErrBudgetExhausted
			}
			retries--
			continue
		}

		parentPath := joinParts(cur.Root, cur.Parts)
		childFD, info, retry, err := resolveChild(parentFD, parentPath, cur.Finger, name)
		_ = syscall.Close(parentFD)
		if err != nil {
			return PathWalk{}, err
		}
		if retry {
			if retries == 0 {
				return PathWalk{}, ErrBudgetExhausted
			}
			retries--
			continue
		}
		_ = syscall.Close(childFD)

		parts := make([]string, len(cur.Parts), len(cur.Parts)+1)
		copy(parts, cur.Parts)
		parts = append(parts, name)

		hops := make([]Hop, len(cur.Hops), len(cur.Hops)+1)
		copy(hops, cur.Hops)
		hops = append(hops, Hop{Name: name, Dev: info.fp.Dev, Ino: info.fp.Ino})

		return PathWalk{
			Root:   cur.Root,
			Parts:  parts,
			Hops:   hops,
			Budget: cur.Budget,
			Finger: info.fp,
			Final:  true,
		}, nil
	}
}

// Fingerprint returns the recorded identity of the walked directory.
func (w *Walker) Fingerprint(p PathWalk) Fingerprint { return p.Finger }

// Revalidate re-checks the final directory once, without retrying.
func (w *Walker) Revalidate(p PathWalk) (bool, error) {
	info, err := lstatInfo(w.Join(p))
	if err != nil {
		return false, mapPathError(err)
	}
	return info.fp == p.Finger, nil
}

// Resolve checks the final inode against the expected value.
func (w *Walker) Resolve(p PathWalk, expected Ino) error {
	if p.Finger.Ino != expected {
		return ErrInodeMismatch
	}
	return nil
}

// RetryBudget returns the remaining retry budget of a walk.
func (w *Walker) RetryBudget(p PathWalk) int { return p.Budget }

// Explain returns the resolved hops of a walk.
func (w *Walker) Explain(p PathWalk) []Hop {
	hops := make([]Hop, len(p.Hops))
	copy(hops, p.Hops)
	return hops
}

// Join returns the absolute path of the walk result.
func (w *Walker) Join(p PathWalk) string {
	path := joinParts(p.Root, p.Parts)
	if filepath.IsAbs(path) {
		return path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// Depth returns how many components the walk has resolved.
func (w *Walker) Depth(p PathWalk) int { return len(p.Parts) }

// O_PATH is not exported by syscall on linux/amd64, but its value is the same
// on all Linux architectures.
const openPath = 0x200000

type fileInfo struct {
	fp   Fingerprint
	mode uint32
}

func (i fileInfo) isDir() bool {
	return i.mode&syscall.S_IFMT == syscall.S_IFDIR
}

func (i fileInfo) isSymlink() bool {
	return i.mode&syscall.S_IFMT == syscall.S_IFLNK
}

func (w *Walker) validateConfig() error {
	if w.cfg.Root == "" {
		return ErrInvalidRoot
	}
	if w.cfg.MaxSegments <= 0 || w.cfg.MaxHops <= 0 || w.cfg.RetryBudget <= 0 {
		return ErrConfigInvalid
	}
	return nil
}

func splitWalkPath(path string) ([]string, error) {
	var parts []string
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		switch part {
		case "", ".":
			continue
		case "..":
			return nil, ErrPathEscape
		default:
			parts = append(parts, part)
		}
	}
	return parts, nil
}

func validComponent(name string) bool {
	return name != "" && name != "." &&
		!strings.ContainsRune(name, filepath.Separator) &&
		!strings.ContainsRune(name, 0)
}

func joinParts(root string, parts []string) string {
	if len(parts) == 0 {
		return root
	}
	all := make([]string, 0, len(parts)+1)
	all = append(all, root)
	all = append(all, parts...)
	return filepath.Join(all...)
}

func lstatInfo(path string) (fileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return fileInfo{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileInfo{}, errors.New("filesystem identity unavailable")
	}
	return fileInfo{
		fp:   Fingerprint{Dev: uint64(st.Dev), Ino: Ino(st.Ino)},
		mode: st.Mode,
	}, nil
}

func fstatInfo(fd int) (fileInfo, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fileInfo{}, err
	}
	return fileInfo{
		fp:   Fingerprint{Dev: uint64(st.Dev), Ino: Ino(st.Ino)},
		mode: st.Mode,
	}, nil
}

func mapPathError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrPathGone), errors.Is(err, ErrNotDirectory),
		errors.Is(err, ErrSymlinkEncountered):
		return err
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOENT),
		errors.Is(err, syscall.ENOTDIR):
		return ErrPathGone
	case errors.Is(err, syscall.ELOOP):
		return ErrSymlinkEncountered
	default:
		return err
	}
}

func openRoot(root string) (int, fileInfo, bool, error) {
	before, err := lstatInfo(root)
	if err != nil {
		return -1, fileInfo{}, false, mapPathError(err)
	}
	if before.isSymlink() {
		return -1, fileInfo{}, false, ErrSymlinkEncountered
	}
	if !before.isDir() {
		return -1, fileInfo{}, false, ErrNotDirectory
	}

	fd, err := syscall.Open(root, openPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, fileInfo{}, false, mapPathError(err)
	}
	info, err := fstatInfo(fd)
	if err != nil {
		_ = syscall.Close(fd)
		return -1, fileInfo{}, false, err
	}
	after, err := lstatInfo(root)
	if err != nil || info.fp != before.fp || after.fp != info.fp || !info.isDir() || !after.isDir() {
		_ = syscall.Close(fd)
		return -1, fileInfo{}, true, nil
	}
	return fd, info, false, nil
}

func openChild(parentFD int, name string) (int, fileInfo, error) {
	fd, err := syscall.Openat(parentFD, name, openPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, fileInfo{}, err
	}
	info, err := fstatInfo(fd)
	if err != nil {
		_ = syscall.Close(fd)
		return -1, fileInfo{}, err
	}
	return fd, info, nil
}

func resolveChild(parentFD int, parentPath string, expected Fingerprint, name string) (int, fileInfo, bool, error) {
	before, err := lstatInfo(parentPath)
	if err != nil {
		return -1, fileInfo{}, false, mapPathError(err)
	}
	if before.fp != expected || !before.isDir() {
		return -1, fileInfo{}, true, nil
	}

	childFD, childInfo, childErr := openChild(parentFD, name)
	afterPath, afterPathErr := lstatInfo(parentPath)
	afterFD, afterFDErr := fstatInfo(parentFD)
	if afterPathErr != nil || afterFDErr != nil ||
		afterPath.fp != before.fp || afterFD.fp != expected ||
		!afterPath.isDir() || !afterFD.isDir() {
		if childFD >= 0 {
			_ = syscall.Close(childFD)
		}
		return -1, fileInfo{}, true, nil
	}
	if childErr != nil {
		return -1, fileInfo{}, false, mapPathError(childErr)
	}
	if !childInfo.isDir() {
		_ = syscall.Close(childFD)
		if childInfo.isSymlink() {
			return -1, fileInfo{}, false, ErrSymlinkEncountered
		}
		return -1, fileInfo{}, false, ErrNotDirectory
	}
	return childFD, childInfo, false, nil
}

func (w *Walker) walkAttempt(parts []string) (PathWalk, bool, error) {
	rootFD, current, retry, err := openRoot(w.cfg.Root)
	if err != nil || retry {
		return PathWalk{}, retry, err
	}
	parentFD := rootFD
	defer func() {
		if parentFD >= 0 {
			_ = syscall.Close(parentFD)
		}
	}()

	outParts := make([]string, 0, len(parts))
	hops := make([]Hop, 0, len(parts))
	for _, name := range parts {
		parentPath := joinParts(w.cfg.Root, outParts)
		childFD, childInfo, retry, err := resolveChild(parentFD, parentPath, current.fp, name)
		if err != nil || retry {
			return PathWalk{}, retry, err
		}

		_ = syscall.Close(parentFD)
		parentFD = childFD
		current = childInfo
		outParts = append(outParts, name)
		hops = append(hops, Hop{Name: name, Dev: childInfo.fp.Dev, Ino: childInfo.fp.Ino})
	}

	return PathWalk{
		Root:   w.cfg.Root,
		Parts:  outParts,
		Hops:   hops,
		Finger: current.fp,
		Final:  true,
	}, false, nil
}

func (w *Walker) openExisting(p PathWalk) (int, bool, error) {
	rootFD, current, retry, err := openRoot(p.Root)
	if err != nil || retry {
		return -1, retry, err
	}
	parentFD := rootFD
	defer func() {
		if parentFD >= 0 {
			_ = syscall.Close(parentFD)
		}
	}()

	if len(p.Parts) != len(p.Hops) {
		return -1, false, ErrPathGone
	}
	if len(p.Parts) == 0 {
		if current.fp != p.Finger {
			return -1, true, nil
		}
		fd := parentFD
		parentFD = -1
		return fd, false, nil
	}

	for i, name := range p.Parts {
		parentPath := joinParts(p.Root, p.Parts[:i])
		childFD, childInfo, retry, err := resolveChild(parentFD, parentPath, current.fp, name)
		if err != nil || retry {
			return -1, retry, err
		}
		if childInfo.fp != (Fingerprint{Dev: p.Hops[i].Dev, Ino: p.Hops[i].Ino}) {
			_ = syscall.Close(childFD)
			return -1, true, nil
		}

		_ = syscall.Close(parentFD)
		parentFD = childFD
		current = childInfo
	}
	if current.fp != p.Finger {
		return -1, true, nil
	}
	fd := parentFD
	parentFD = -1
	return fd, false, nil
}

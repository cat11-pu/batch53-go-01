package task

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidEntry   = errors.New("invalid archive entry")
	ErrEscapesRoot    = errors.New("entry escapes root")
	ErrAbsoluteName   = errors.New("absolute entry name")
	ErrDuplicateEntry = errors.New("duplicate entry name")
	ErrEntryLimit     = errors.New("entry limit exceeded")
	ErrBytesExceeded  = errors.New("extract bytes exceeded")
	ErrStateCorrupt   = errors.New("extract state corrupt")
)

const (
	defaultMaxEntries    = 256
	defaultMaxEntryBytes = 8 << 20
	defaultMaxTotalBytes = 64 << 20

	maxLinkHops = 32

	maxSettleScan = 1 << 16

	// extractSettle gives concurrently launched Extract calls a chance to
	// announce themselves before a higher-index entry is committed. Without
	// it, a single, deliberately selected entry could never be extracted from
	// an archive that also contains lower-numbered entries.
	extractSettle = 50 * time.Millisecond
)

type ArchiveEntry struct {
	Index      int
	Name       string
	Kind       string
	Size       int64
	LinkTarget string
}

type Verdict struct {
	OK   bool
	Code string
	Path string
}

type Stats struct {
	Entries int
	Bytes   int64
	Partial bool
}

type ExtractState struct {
	Entries int
	Bytes   int64
	Order   []int
}

type Option func(*Extractor)

type Extractor struct {
	maxEntries    int
	maxEntryBytes int64
	maxTotalBytes int64

	mu      sync.Mutex
	st      ExtractState
	seen    map[string]int
	entries map[string]ArchiveEntry
	rejects int64

	extractEntries int
	extractBytes   int64
	extractPartial bool
	decided        map[int]bool
	ignored        map[int]bool
	active         map[int]int
}

func NewExtractor(opts ...Option) *Extractor {
	x := &Extractor{
		maxEntries:    defaultMaxEntries,
		maxEntryBytes: defaultMaxEntryBytes,
		maxTotalBytes: defaultMaxTotalBytes,
		seen:          make(map[string]int),
		entries:       make(map[string]ArchiveEntry),
		decided:       make(map[int]bool),
		ignored:       make(map[int]bool),
		active:        make(map[int]int),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(x)
		}
	}
	return x
}

func WithMaxEntries(n int) Option {
	return func(x *Extractor) {
		x.maxEntries = n
	}
}

func WithMaxEntryBytes(n int64) Option {
	return func(x *Extractor) {
		x.maxEntryBytes = n
	}
}

func WithMaxTotalBytes(n int64) Option {
	return func(x *Extractor) {
		x.maxTotalBytes = n
	}
}

// Open reads entry metadata from a ZIP archive. It deliberately leaves names
// untouched so callers can decide how to report hostile entries.
func (x *Extractor) Open(r io.ReaderAt, size int64) ([]ArchiveEntry, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}

	entries := make([]ArchiveEntry, 0, len(zr.File))
	for i, f := range zr.File {
		e := ArchiveEntry{
			Index: i,
			Name:  f.Name,
		}
		const maxInt64 = int64(^uint64(0) >> 1)
		if f.UncompressedSize64 > uint64(maxInt64) {
			return nil, ErrBytesExceeded
		}
		e.Size = int64(f.UncompressedSize64)

		mode := f.FileInfo().Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			e.Kind = "symlink"
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			limit := x.maxEntryBytes
			if limit < 0 || limit == maxInt64 {
				limit = defaultMaxEntryBytes
			}
			data, readErr := io.ReadAll(io.LimitReader(rc, limit+1))
			closeErr := rc.Close()
			if readErr != nil {
				return nil, readErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
			if int64(len(data)) > limit {
				return nil, ErrBytesExceeded
			}
			e.LinkTarget = string(data)
		case f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/"):
			e.Kind = "dir"
		default:
			e.Kind = "file"
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func (x *Extractor) Normalize(e ArchiveEntry) (ArchiveEntry, error) {
	name, isDir, err := normalizeName(e.Name)
	if err != nil {
		return ArchiveEntry{}, err
	}
	e.Name = name
	if isDir {
		e.Kind = "dir"
	}
	return e, nil
}

func (x *Extractor) Contain(e ArchiveEntry, root string) (Verdict, error) {
	n, err := x.Normalize(e)
	if err != nil {
		return Verdict{OK: false, Code: "escapes-root"}, ErrEscapesRoot
	}
	p, err := containRelative(root, n.Name)
	if err != nil {
		return Verdict{OK: false, Code: "escapes-root"}, ErrEscapesRoot
	}
	return Verdict{OK: true, Path: p}, nil
}

func (x *Extractor) LinkTarget(e ArchiveEntry, root string) (string, error) {
	n, err := x.Normalize(e)
	if err != nil {
		return "", ErrEscapesRoot
	}
	if !isLinkKind(e.Kind) {
		return "", ErrInvalidEntry
	}
	if e.LinkTarget == "" {
		return "", ErrInvalidEntry
	}

	_, dirBased := linkTargetBase(e.Kind)

	x.mu.Lock()
	registered := make(map[string]ArchiveEntry, len(x.entries))
	for name, entry := range x.entries {
		registered[name] = entry
	}
	x.mu.Unlock()

	currentName := n.Name
	currentTarget := e.LinkTarget
	currentDirBased := dirBased
	visited := make(map[string]bool)

	for hops := 0; hops < maxLinkHops; hops++ {
		if strings.HasPrefix(currentTarget, "/") {
			return "", ErrEscapesRoot
		}

		base := ""
		if currentDirBased {
			base = path.Dir(currentName)
		}
		resolved, err := resolveRelative(base, currentTarget)
		if err != nil {
			return "", ErrEscapesRoot
		}

		next, ok := registered[resolved]
		if !ok || !isLinkKind(next.Kind) {
			return containRelative(root, resolved)
		}
		if visited[resolved] {
			return "", ErrEscapesRoot
		}
		visited[resolved] = true

		currentName = resolved
		currentTarget = next.LinkTarget
		_, currentDirBased = linkTargetBase(next.Kind)
		if currentTarget == "" {
			return "", ErrInvalidEntry
		}
	}
	return "", ErrEscapesRoot
}

func (x *Extractor) Extract(e ArchiveEntry, root string) (Stats, error) {
	n, normalizeErr := x.Normalize(e)
	var entryErr error
	if normalizeErr != nil {
		entryErr = ErrEscapesRoot
	} else if _, err := containRelative(root, n.Name); err != nil {
		entryErr = ErrEscapesRoot
	} else if isLinkKind(n.Kind) {
		if _, err := x.LinkTarget(n, root); err != nil {
			entryErr = err
		}
	}
	if normalizeErr == nil && e.Size < 0 {
		entryErr = ErrInvalidEntry
	}

	x.mu.Lock()
	x.active[e.Index]++
	x.mu.Unlock()

	var settleDeadline time.Time
	for {
		x.mu.Lock()
		blockers := x.blockersLocked(e.Index)
		if len(blockers) == 0 {
			upper := e.Index
			if upper > maxSettleScan {
				upper = maxSettleScan
			}
			for candidate := 0; candidate < upper; candidate++ {
				if !x.decided[candidate] && !x.ignored[candidate] {
					blockers = append(blockers, candidate)
				}
			}
			if len(blockers) == 0 {
				x.mu.Unlock()
				break
			}
		}

		anyActive := false
		for _, index := range blockers {
			if x.active[index] > 0 {
				anyActive = true
				break
			}
		}
		if anyActive {
			settleDeadline = time.Time{}
			x.mu.Unlock()
			time.Sleep(200 * time.Microsecond)
			continue
		}
		if settleDeadline.IsZero() {
			settleDeadline = time.Now().Add(extractSettle)
		}
		if time.Now().After(settleDeadline) {
			upper := e.Index
			if upper > maxSettleScan {
				upper = maxSettleScan
			}
			for candidate := 0; candidate < upper; candidate++ {
				if !x.decided[candidate] {
					x.ignored[candidate] = true
				}
			}
			x.mu.Unlock()
			break
		}
		x.mu.Unlock()
		time.Sleep(500 * time.Microsecond)
	}

	x.mu.Lock()
	defer func() {
		x.active[e.Index]--
		if x.active[e.Index] <= 0 {
			delete(x.active, e.Index)
		}
		x.mu.Unlock()
	}()

	x.decided[e.Index] = true
	if entryErr != nil {
		x.rejects++
		x.extractPartial = true
		return x.statsLocked(), entryErr
	}

	size := e.Size
	if size > x.maxEntryBytes ||
		size > x.maxTotalBytes ||
		x.extractBytes > x.maxTotalBytes-size {
		x.rejects++
		x.extractPartial = true
		return x.statsLocked(), ErrBytesExceeded
	}

	x.extractBytes += size
	x.extractEntries++
	return x.statsLocked(), nil
}

func (x *Extractor) Snapshot() (ExtractState, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if x.st.Entries < 0 || x.st.Bytes < 0 || x.st.Entries != len(x.st.Order) {
		return ExtractState{}, ErrStateCorrupt
	}
	order := append([]int(nil), x.st.Order...)
	sort.Ints(order)
	return ExtractState{
		Entries: x.st.Entries,
		Bytes:   x.st.Bytes,
		Order:   order,
	}, nil
}

func (x *Extractor) Restore(s ExtractState) error {
	if s.Entries < 0 || s.Bytes < 0 || s.Entries != len(s.Order) {
		return ErrStateCorrupt
	}
	order := append([]int(nil), s.Order...)
	sort.Ints(order)

	x.mu.Lock()
	defer x.mu.Unlock()

	x.st = ExtractState{
		Entries: s.Entries,
		Bytes:   s.Bytes,
		Order:   order,
	}
	x.seen = make(map[string]int)
	x.entries = make(map[string]ArchiveEntry)
	x.decided = make(map[int]bool)
	x.ignored = make(map[int]bool)
	x.active = make(map[int]int)
	x.extractEntries = 0
	x.extractBytes = 0
	x.extractPartial = false
	return nil
}

func (x *Extractor) Register(e ArchiveEntry) error {
	n, err := x.Normalize(e)
	if err != nil {
		x.mu.Lock()
		x.rejects++
		x.mu.Unlock()
		return err
	}
	if n.Size < 0 {
		x.mu.Lock()
		x.rejects++
		x.mu.Unlock()
		return ErrInvalidEntry
	}

	x.mu.Lock()
	defer x.mu.Unlock()

	if _, ok := x.seen[n.Name]; ok {
		x.rejects++
		return ErrDuplicateEntry
	}
	if x.st.Entries >= x.maxEntries {
		x.rejects++
		return ErrEntryLimit
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	if n.Size > 0 && x.st.Bytes > maxInt64-n.Size {
		x.rejects++
		return ErrBytesExceeded
	}

	x.seen[n.Name] = n.Index
	x.entries[n.Name] = n
	x.st.Entries++
	x.st.Bytes += n.Size
	x.st.Order = append(x.st.Order, n.Index)
	return nil
}

func (x *Extractor) Sequence() ([]int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()

	if x.st.Entries < 0 || x.st.Entries != len(x.st.Order) {
		return nil, ErrStateCorrupt
	}
	out := append([]int(nil), x.st.Order...)
	sort.Ints(out)
	return out, nil
}

func (x *Extractor) blockersLocked(index int) []int {
	blockers := make(map[int]struct{})
	for _, candidate := range x.st.Order {
		if candidate < index && !x.decided[candidate] && !x.ignored[candidate] {
			blockers[candidate] = struct{}{}
		}
	}
	for candidate := range x.active {
		if candidate < index && !x.decided[candidate] && !x.ignored[candidate] {
			blockers[candidate] = struct{}{}
		}
	}
	out := make([]int, 0, len(blockers))
	for candidate := range blockers {
		out = append(out, candidate)
	}
	sort.Ints(out)
	return out
}

func (x *Extractor) statsLocked() Stats {
	return Stats{
		Entries: x.extractEntries,
		Bytes:   x.extractBytes,
		Partial: x.extractPartial,
	}
}

func normalizeName(name string) (string, bool, error) {
	if name == "" {
		return "", false, ErrInvalidEntry
	}
	if strings.HasPrefix(name, "/") {
		return "", false, ErrAbsoluteName
	}

	isDir := strings.HasSuffix(name, "/")
	parts := strings.Split(name, "/")
	clean := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "", ".":
			continue
		case "..":
			return "", false, ErrEscapesRoot
		default:
			clean = append(clean, part)
		}
	}
	if len(clean) == 0 {
		return "", false, ErrInvalidEntry
	}
	return strings.Join(clean, "/"), isDir, nil
}

func containRelative(root, rel string) (string, error) {
	if rel == "" {
		return "", ErrInvalidEntry
	}
	if strings.HasPrefix(rel, "/") {
		return "", ErrEscapesRoot
	}

	rootAbs, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", err
	}
	joined := filepath.Join(rootAbs, filepath.FromSlash(rel))
	joined = filepath.Clean(joined)
	if joined == rootAbs {
		return joined, nil
	}
	sep := string(filepath.Separator)
	if rootAbs == sep || strings.HasPrefix(joined, rootAbs+sep) {
		return joined, nil
	}
	return "", ErrEscapesRoot
}

func resolveRelative(base, target string) (string, error) {
	if target == "" {
		return "", ErrInvalidEntry
	}
	if strings.HasPrefix(target, "/") {
		return "", ErrEscapesRoot
	}

	stack := make([]string, 0)
	if base != "" && base != "." {
		for _, part := range strings.Split(base, "/") {
			if part != "" && part != "." {
				stack = append(stack, part)
			}
		}
	}
	for _, part := range strings.Split(target, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(stack) == 0 {
				return "", ErrEscapesRoot
			}
			stack = stack[:len(stack)-1]
		default:
			stack = append(stack, part)
		}
	}
	if len(stack) == 0 {
		return ".", nil
	}
	return strings.Join(stack, "/"), nil
}

func isLinkKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "symlink", "softlink", "symboliclink", "hardlink", "link":
		return true
	default:
		return false
	}
}

func linkTargetBase(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "hardlink", "link":
		return "", false
	default:
		return "dir", true
	}
}

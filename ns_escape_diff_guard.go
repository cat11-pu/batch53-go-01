package task

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

var (
	ErrInvalidConfig      = errors.New("invalid config")
	ErrContainerUnknown   = errors.New("container unknown")
	ErrSnapshotIncomplete = errors.New("snapshot incomplete")
	ErrProfileEmpty       = errors.New("profile has no allowed links")
	ErrProfileMissing     = errors.New("profile missing")
	ErrSignatureEmpty     = errors.New("signature empty")
	ErrSuppressExpired    = errors.New("suppress deadline in the past")
)

// NsKind names one of the namespace links tracked for a container.
type NsKind string

const (
	NsInit NsKind = "init"
	NsMnt  NsKind = "mnt"
	NsPid  NsKind = "pid"
	NsUser NsKind = "user"
)

// NsLink is one namespace link and its observed target.
type NsLink struct {
	Kind   NsKind
	Target string
}

// NsSnapshot is a view of a container namespace set at one moment.
type NsSnapshot struct {
	Container string
	Seq       int64
	TakenAt   time.Time
	Links     []NsLink
}

// Link reports the target recorded for one namespace kind.
func (s NsSnapshot) Link(k NsKind) (string, bool) {
	for _, link := range s.Links {
		if link.Kind == k {
			return link.Target, true
		}
	}
	return "", false
}

// NsCombo is the allowed namespace combination of a container.
type NsCombo struct {
	Container string
	Allowed   []NsLink
}

// Escape is one namespace link change between two snapshots.
type Escape struct {
	Container string
	Kind      NsKind
	Prev      string
	Cur       string
	Signature string
}

// Verdict is the outcome of judging one escape.
type Verdict string

const (
	VerdictAllow      Verdict = "allow"
	VerdictAlert      Verdict = "alert"
	VerdictSuppressed Verdict = "suppressed"
)

// Config tunes the guard.
type Config struct {
	Root         string
	HistoryLimit int
	Now          func() time.Time
}

// Guard tracks namespace snapshots and judges escapes.
type Guard struct {
	cfg          Config
	mu           sync.Mutex
	histories    map[string][]NsSnapshot
	sequences    map[string]int64
	profiles     map[string]NsCombo
	suppressions map[string]time.Time
}

// NewGuard builds a guard over the configured namespace root.
func NewGuard(cfg Config) *Guard {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Guard{
		cfg:          cfg,
		histories:    make(map[string][]NsSnapshot),
		sequences:    make(map[string]int64),
		profiles:     make(map[string]NsCombo),
		suppressions: make(map[string]time.Time),
	}
}

// Capture reads the namespace links of one container into a snapshot.
func (g *Guard) Capture(cid string) (NsSnapshot, error) {
	if g.cfg.Root == "" || g.cfg.HistoryLimit <= 0 {
		return NsSnapshot{}, ErrInvalidConfig
	}
	if cid == "" {
		return NsSnapshot{}, ErrContainerUnknown
	}

	links, err := g.readLinks(cid)
	if err != nil {
		return NsSnapshot{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	seq := g.nextSequenceLocked(cid)
	snap := NsSnapshot{
		Container: cid,
		Seq:       seq,
		TakenAt:   g.cfg.Now(),
		Links:     links,
	}
	g.appendSnapshotLocked(cid, snap)
	return cloneSnapshot(snap), nil
}

// Profile registers the allowed namespace combination of a container.
func (g *Guard) Profile(cid string, allowed NsCombo) error {
	if len(allowed.Allowed) == 0 {
		return ErrProfileEmpty
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.profiles[cid] = NsCombo{
		Container: cid,
		Allowed:   cloneLinks(allowed.Allowed),
	}
	return nil
}

// Diff lists the link changes of cur relative to prev.
func (g *Guard) Diff(prev, cur NsSnapshot) []Escape {
	if prev.Container != cur.Container {
		return nil
	}

	var escapes []Escape
	for _, kind := range nsKindOrder {
		curTarget, curOK := cur.Link(kind)
		if !curOK {
			continue
		}
		prevTarget, prevOK := prev.Link(kind)
		if prevOK && prevTarget == curTarget {
			continue
		}
		escapes = append(escapes, Escape{
			Container: cur.Container,
			Kind:      kind,
			Prev:      prevTarget,
			Cur:       curTarget,
			Signature: cur.Container + "/" + string(kind) + "/" + curTarget,
		})
	}
	return escapes
}

// Decide judges one escape against the profile and suppression window.
func (g *Guard) Decide(esc Escape) (Verdict, error) {
	if esc.Signature == "" {
		return "", ErrSignatureEmpty
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	profile, ok := g.profiles[esc.Container]
	if !ok {
		return "", ErrProfileMissing
	}

	now := g.cfg.Now()
	if until, ok := g.suppressions[esc.Signature]; ok && now.Before(until) {
		return VerdictSuppressed, nil
	}

	for _, link := range profile.Allowed {
		if link.Kind == esc.Kind && link.Target == esc.Cur {
			return VerdictAllow, nil
		}
	}
	return VerdictAlert, nil
}

// Suppress mutes one signature until the given deadline.
func (g *Guard) Suppress(cid string, sig string, until time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !until.After(g.cfg.Now()) {
		return ErrSuppressExpired
	}
	g.suppressions[sig] = until
	return nil
}

// History returns the retained snapshots of a container, oldest first.
func (g *Guard) History(cid string, n int) []NsSnapshot {
	if n <= 0 {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	hist := g.histories[cid]
	if len(hist) == 0 {
		return nil
	}
	if n > len(hist) {
		n = len(hist)
	}

	out := make([]NsSnapshot, n)
	for i := 0; i < n; i++ {
		out[i] = cloneSnapshot(hist[len(hist)-n+i])
	}
	return out
}

// Latest returns the most recent retained snapshot of a container.
func (g *Guard) Latest(cid string) (NsSnapshot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	hist := g.histories[cid]
	if len(hist) == 0 {
		return NsSnapshot{}, false
	}
	return cloneSnapshot(hist[len(hist)-1]), true
}

// Reconcile drops expired suppressions and reports how many were removed.
func (g *Guard) Reconcile() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.cfg.Now()
	removed := 0
	for sig, until := range g.suppressions {
		if !until.After(now) {
			delete(g.suppressions, sig)
			removed++
		}
	}
	return removed, nil
}

var nsKindOrder = [...]NsKind{NsInit, NsMnt, NsPid, NsUser}

const (
	stateDirectoryName = ".ns_escape_guard"
	sequenceFileName   = "seq"
)

var sequenceFileMu sync.Mutex

func (g *Guard) readLinks(cid string) ([]NsLink, error) {
	links := make([]NsLink, 0, len(nsKindOrder))
	for _, kind := range nsKindOrder {
		target, err := os.Readlink(filepath.Join(g.cfg.Root, cid, "ns", string(kind)))
		if err != nil {
			return nil, ErrSnapshotIncomplete
		}
		links = append(links, NsLink{Kind: kind, Target: target})
	}
	return links, nil
}

func (g *Guard) nextSequenceLocked(cid string) int64 {
	sequenceFileMu.Lock()
	defer sequenceFileMu.Unlock()

	last := g.sequences[cid]
	if persisted := readSequence(g.cfg.Root, cid); persisted > last {
		last = persisted
	}
	next := last + 1
	writeSequence(g.cfg.Root, cid, next)
	g.sequences[cid] = next
	return next
}

func (g *Guard) appendSnapshotLocked(cid string, snap NsSnapshot) {
	hist := append(g.histories[cid], snap)
	if len(hist) > g.cfg.HistoryLimit {
		overflow := len(hist) - g.cfg.HistoryLimit
		copy(hist, hist[overflow:])
		for i := len(hist) - overflow; i < len(hist); i++ {
			hist[i] = NsSnapshot{}
		}
		hist = hist[:g.cfg.HistoryLimit]
	}
	g.histories[cid] = hist
}

func readSequence(root, cid string) int64 {
	data, err := os.ReadFile(sequencePath(root, cid))
	if err != nil {
		return 0
	}
	seq, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || seq < 0 {
		return 0
	}
	return seq
}

func writeSequence(root, cid string, seq int64) {
	path := sequencePath(root, cid)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	file, err := os.CreateTemp(dir, sequenceFileName+"-*")
	if err != nil {
		return
	}
	name := file.Name()
	if _, err := file.WriteString(strconv.FormatInt(seq, 10)); err != nil {
		file.Close()
		os.Remove(name)
		return
	}
	if err := file.Close(); err != nil {
		os.Remove(name)
		return
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
	}
}

func sequencePath(root, cid string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(cid))
	return filepath.Join(root, stateDirectoryName, sequenceFileName, encoded)
}

func cloneSnapshot(snap NsSnapshot) NsSnapshot {
	snap.Links = cloneLinks(snap.Links)
	return snap
}

func cloneLinks(links []NsLink) []NsLink {
	if links == nil {
		return nil
	}
	out := make([]NsLink, len(links))
	copy(out, links)
	return out
}

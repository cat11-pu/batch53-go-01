package task

import (
	"bufio"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadMountInfo    = errors.New("malformed mountinfo line")
	ErrUnknownMount    = errors.New("unknown mount point")
	ErrInvalidTarget   = errors.New("invalid propagation target")
	ErrSharedInSandbox = errors.New("shared propagation inside sandbox")
	ErrDuplicateMount  = errors.New("duplicate mount point")
	ErrGenerationGone  = errors.New("generation evicted")
	ErrInvalidRoot     = errors.New("invalid sandbox root")
)

// Decision 是挂载准入结论。
type Decision int

const (
	// DecisionAllow 表示允许进入。
	DecisionAllow Decision = iota
	// DecisionDeny 表示拒绝进入。
	DecisionDeny
)

// MountEntry 是一条挂载信息。
type MountEntry struct {
	ID         int
	Parent     int
	MajorMinor string
	Root       string
	MountPoint string
	Options    string
	Optional   string
	FSType     string
	Source     string
	PeerGroup  int
}

// Config 是挂载传播防护的参数。
type Config struct {
	SandboxRoot    string
	MaxGenerations int
	Now            func() time.Time
}

// Guard 管理挂载登记、传播形态转换与快照。
type Guard struct {
	cfg      Config
	mu       sync.Mutex
	entries  []MountEntry
	byPoint  map[string]int
	snaps    map[uint64][]MountEntry
	gen      uint64
	baseline map[int]struct{}
}

// NewGuard 构造挂载传播防护。
func NewGuard(cfg Config) *Guard {
	return &Guard{
		cfg:      cfg,
		byPoint:  make(map[string]int),
		snaps:    make(map[uint64][]MountEntry),
		baseline: make(map[int]struct{}),
	}
}

// Parse 解析 mountinfo 文本。
func (g *Guard) Parse(mountinfo []byte) ([]MountEntry, error) {
	var entries []MountEntry
	sc := bufio.NewScanner(strings.NewReader(string(mountinfo)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			return nil, ErrBadMountInfo
		}
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || sep+3 > len(fields) {
			return nil, ErrBadMountInfo
		}
		id, err := strconv.Atoi(fields[0])
		if err != nil {
			return nil, ErrBadMountInfo
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil {
			return nil, ErrBadMountInfo
		}
		optional := strings.Join(fields[6:sep], " ")
		peer := 0
		for _, tok := range fields[6:sep] {
			if strings.HasPrefix(tok, "shared:") {
				if n, err := strconv.Atoi(strings.TrimPrefix(tok, "shared:")); err == nil {
					peer = n
				}
			}
		}
		entries = append(entries, MountEntry{
			ID:         id,
			Parent:     parent,
			MajorMinor: fields[2],
			Root:       fields[3],
			MountPoint: fields[4],
			Options:    fields[5],
			Optional:   optional,
			FSType:     fields[sep+1],
			Source:     fields[sep+2],
			PeerGroup:  peer,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	// 可选字段整体缺失的绑定挂载继承父挂载的 peer group。
	byID := make(map[int]int, len(entries))
	for i, e := range entries {
		byID[e.ID] = i
	}
	for i, e := range entries {
		if e.Optional != "" || e.PeerGroup != 0 {
			continue
		}
		if pi, ok := byID[e.Parent]; ok && entries[pi].PeerGroup != 0 {
			entries[i].PeerGroup = entries[pi].PeerGroup
		}
	}
	return entries, nil
}

// Admit 裁决一条挂载能否进入沙箱。
func (g *Guard) Admit(e MountEntry) (Decision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.byPoint[e.MountPoint]; ok {
		return DecisionDeny, ErrDuplicateMount
	}
	inside, err := g.inSandbox(e.MountPoint)
	if err != nil {
		return DecisionDeny, err
	}
	if inside && e.PeerGroup != 0 {
		return DecisionDeny, ErrSharedInSandbox
	}
	return DecisionAllow, nil
}

// Convert 把挂载点的传播形态改为目标形态。
func (g *Guard) Convert(e MountEntry, target string) error {
	if target != "private" && target != "slave" {
		return ErrInvalidTarget
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := g.byPoint[e.MountPoint]
	if !ok {
		return ErrUnknownMount
	}
	cur := &g.entries[idx]
	if formOf(*cur) == target {
		return nil
	}
	switch target {
	case "private":
		cur.PeerGroup = 0
		cur.Optional = stripPropagationTokens(cur.Optional)
	case "slave":
		pg := cur.PeerGroup
		cur.PeerGroup = 0
		cur.Optional = stripPropagationTokens(cur.Optional)
		cur.Optional = joinOptional(cur.Optional, "master:"+strconv.Itoa(pg))
	}
	g.pushSnapshotLocked()
	return nil
}

// Peers 返回与给定挂载同 peer group 的其他挂载。
func (g *Guard) Peers(e MountEntry) ([]MountEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := g.byPoint[e.MountPoint]
	if !ok {
		return nil, ErrUnknownMount
	}
	pg := g.entries[idx].PeerGroup
	if pg == 0 {
		return []MountEntry{}, nil
	}
	var peers []MountEntry
	for _, m := range g.entries {
		if m.PeerGroup == pg && m.MountPoint != e.MountPoint {
			peers = append(peers, m)
		}
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].ID < peers[j].ID })
	return peers, nil
}

// Leaks 找出沙箱内新出现的 peer group。
func (g *Guard) Leaks(entries []MountEntry) []MountEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.leaksLocked(entries)
}

// Snapshot 返回当前登记状态与代数。
func (g *Guard) Snapshot() ([]MountEntry, uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return copyEntries(g.entries), g.gen
}

// Rollback 回滚到指定代。
func (g *Guard) Rollback(gen uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap, ok := g.snaps[gen]
	if !ok {
		return ErrGenerationGone
	}
	g.entries = copyEntries(snap)
	g.reindexLocked()
	for cur := range g.snaps {
		if cur > gen {
			delete(g.snaps, cur)
		}
	}
	g.gen = gen
	return nil
}

// Load 登记一组挂载点作为当前状态。
func (g *Guard) Load(entries []MountEntry) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if _, ok := seen[e.MountPoint]; ok {
			return ErrDuplicateMount
		}
		seen[e.MountPoint] = struct{}{}
	}
	g.entries = copyEntries(entries)
	g.reindexLocked()
	g.snaps = make(map[uint64][]MountEntry)
	g.gen = 0
	g.pushSnapshotLocked()
	return nil
}

// Generations 返回保留的快照代数。
func (g *Guard) Generations() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.snaps)
}

// Form 返回挂载点当前的传播形态。
func (g *Guard) Form(path string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	idx, ok := g.byPoint[path]
	if !ok {
		return "", ErrUnknownMount
	}
	return formOf(g.entries[idx]), nil
}

// Seal 核对一批挂载并登记宿主侧 peer group 基线。
func (g *Guard) Seal(entries []MountEntry) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if leaks := g.leaksLocked(entries); len(leaks) > 0 {
		return 0, ErrSharedInSandbox
	}
	baseline := make(map[int]struct{})
	sealed := 0
	seen := make(map[string]struct{})
	for _, e := range entries {
		inside, err := g.inSandbox(e.MountPoint)
		if err != nil {
			return 0, err
		}
		if inside {
			if _, ok := seen[e.MountPoint]; !ok {
				seen[e.MountPoint] = struct{}{}
				sealed++
			}
			continue
		}
		if e.PeerGroup != 0 {
			baseline[e.PeerGroup] = struct{}{}
		}
	}
	g.baseline = baseline
	return sealed, nil
}

// inSandbox 判断路径是否位于沙箱根之下。
func (g *Guard) inSandbox(path string) (bool, error) {
	root := g.cfg.SandboxRoot
	if root == "" {
		return false, ErrInvalidRoot
	}
	root = filepath.Clean(root)
	p := filepath.Clean(path)
	if root == string(filepath.Separator) {
		return filepath.IsAbs(p), nil
	}
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator)), nil
}

// leaksLocked 以沙箱外挂载的 peer group 为基线找出沙箱内的泄漏。
func (g *Guard) leaksLocked(entries []MountEntry) []MountEntry {
	baseline := make(map[int]struct{})
	for _, e := range entries {
		inside, err := g.inSandbox(e.MountPoint)
		if err != nil || inside {
			continue
		}
		if e.PeerGroup != 0 {
			baseline[e.PeerGroup] = struct{}{}
		}
	}
	var leaks []MountEntry
	seen := make(map[string]struct{})
	for _, e := range entries {
		inside, err := g.inSandbox(e.MountPoint)
		if err != nil || !inside || e.PeerGroup == 0 {
			continue
		}
		if _, ok := baseline[e.PeerGroup]; ok {
			continue
		}
		if _, dup := seen[e.MountPoint]; dup {
			continue
		}
		seen[e.MountPoint] = struct{}{}
		leaks = append(leaks, e)
	}
	sort.Slice(leaks, func(i, j int) bool { return leaks[i].ID < leaks[j].ID })
	return leaks
}

// pushSnapshotLocked 落一代新快照并按上限丢弃最旧代。
func (g *Guard) pushSnapshotLocked() {
	g.gen++
	g.snaps[g.gen] = copyEntries(g.entries)
	max := g.cfg.MaxGenerations
	if max <= 0 {
		return
	}
	for len(g.snaps) > max {
		oldest := g.gen
		for gen := range g.snaps {
			if gen < oldest {
				oldest = gen
			}
		}
		delete(g.snaps, oldest)
	}
}

// reindexLocked 重建挂载点索引。
func (g *Guard) reindexLocked() {
	g.byPoint = make(map[string]int, len(g.entries))
	for i, e := range g.entries {
		g.byPoint[e.MountPoint] = i
	}
}

// formOf 推导挂载的当前传播形态。
func formOf(e MountEntry) string {
	if e.PeerGroup != 0 {
		return "shared"
	}
	for _, tok := range strings.Fields(e.Optional) {
		if strings.HasPrefix(tok, "master:") {
			return "slave"
		}
	}
	return "private"
}

// stripPropagationTokens 移除可选字段里的传播标记。
func stripPropagationTokens(optional string) string {
	if optional == "" {
		return ""
	}
	var kept []string
	for _, tok := range strings.Fields(optional) {
		if strings.HasPrefix(tok, "shared:") || strings.HasPrefix(tok, "master:") {
			continue
		}
		kept = append(kept, tok)
	}
	return strings.Join(kept, " ")
}

// joinOptional 向可选字段追加一个标记。
func joinOptional(optional, tok string) string {
	if optional == "" {
		return tok
	}
	return optional + " " + tok
}

// copyEntries 返回挂载条目的副本。
func copyEntries(entries []MountEntry) []MountEntry {
	out := make([]MountEntry, len(entries))
	copy(out, entries)
	return out
}

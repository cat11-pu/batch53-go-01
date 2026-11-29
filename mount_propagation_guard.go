package task

import (
	"errors"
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
	cfg Config
}

// NewGuard 构造挂载传播防护。
func NewGuard(cfg Config) *Guard {
	return &Guard{cfg: cfg}
}

// Parse 解析 mountinfo 文本。
func (g *Guard) Parse(mountinfo []byte) ([]MountEntry, error) {
	return nil, errNotImplemented
}

// Admit 裁决一条挂载能否进入沙箱。
func (g *Guard) Admit(e MountEntry) (Decision, error) {
	return DecisionAllow, errNotImplemented
}

// Convert 把挂载点的传播形态改为目标形态。
func (g *Guard) Convert(e MountEntry, target string) error {
	return errNotImplemented
}

// Peers 返回与给定挂载同 peer group 的其他挂载。
func (g *Guard) Peers(e MountEntry) ([]MountEntry, error) {
	return nil, errNotImplemented
}

// Leaks 找出沙箱内新出现的 peer group。
func (g *Guard) Leaks(entries []MountEntry) []MountEntry {
	return nil
}

// Snapshot 返回当前登记状态与代数。
func (g *Guard) Snapshot() ([]MountEntry, uint64) {
	return nil, 0
}

// Rollback 回滚到指定代。
func (g *Guard) Rollback(gen uint64) error {
	return errNotImplemented
}

// Load 登记一组挂载点作为当前状态。
func (g *Guard) Load(entries []MountEntry) error {
	return errNotImplemented
}

// Generations 返回保留的快照代数。
func (g *Guard) Generations() int {
	return 0
}

// Form 返回挂载点当前的传播形态。
func (g *Guard) Form(path string) (string, error) {
	return "", errNotImplemented
}

// Seal 核对一批挂载并登记宿主侧 peer group 基线。
func (g *Guard) Seal(entries []MountEntry) (int, error) {
	return 0, errNotImplemented
}

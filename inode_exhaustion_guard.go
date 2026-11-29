package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrUnknownSubtree = errors.New("unknown subtree")
	ErrInvalidCount   = errors.New("invalid count")
	ErrQuotaExhausted = errors.New("inode quota exhausted")
	ErrNoSamples      = errors.New("no usage samples")
	ErrNotTemporary   = errors.New("not a temporary directory")
	ErrNoProgress     = errors.New("nothing reclaimed")
)

// Level 是子树 inode 用量的分级判定。
type Level int

const (
	// LevelOK 表示用量正常。
	LevelOK Level = iota
	// LevelWarn 表示越过预警阈值，仍允许创建。
	LevelWarn
	// LevelDeny 表示越过拒绝阈值，进入前置拒绝。
	LevelDeny
)

// Config 是 inode 防护的参数。
type Config struct {
	WarnRatio float64
	DenyRatio float64
	Window    int
	Now       func() time.Time
}

// InodeBudget 是一个子树的容量与用量快照。
type InodeBudget struct {
	Sub    string
	Cap    uint64
	Used   uint64
	WarnAt uint64
	DenyAt uint64
}

// Guard 跟踪多个子树的 inode 用量并预测耗尽时间。
type Guard struct {
	cfg Config
}

// NewGuard 构造 inode 防护。
func NewGuard(cfg Config) *Guard {
	return &Guard{cfg: cfg}
}

// Budget 登记子树的 inode 容量。
func (g *Guard) Budget(sub string, inodes uint64) error {
	return errNotImplemented
}

// BudgetOf 返回子树的容量与用量快照。
func (g *Guard) BudgetOf(sub string) (InodeBudget, error) {
	return InodeBudget{}, errNotImplemented
}

// Charge 按目录增量记账。
func (g *Guard) Charge(sub, dir string, n int64) error {
	return errNotImplemented
}

// Calibrate 用文件系统的 total 与 free 回读校准用量。
func (g *Guard) Calibrate(sub string, total, free uint64) error {
	return errNotImplemented
}

// Forecast 预测子树到达拒绝阈值的剩余时间。
func (g *Guard) Forecast(sub string) (time.Duration, error) {
	return 0, errNotImplemented
}

// Verdict 返回子树当前的分级判定。
func (g *Guard) Verdict(sub string) (Level, error) {
	return LevelOK, errNotImplemented
}

// Reclaim 回收超过保留期的临时目录，最多 n 个。
func (g *Guard) Reclaim(sub string, n int) (int, error) {
	return 0, errNotImplemented
}

// Stats 返回子树的已用与容量。
func (g *Guard) Stats(sub string) (used, cap uint64) {
	return 0, 0
}

// RegisterTemp 把目录登记为受保留期保护的临时目录。
func (g *Guard) RegisterTemp(sub, dir string, retain time.Duration) error {
	return errNotImplemented
}

// DeregisterTemp 取消临时目录登记。
func (g *Guard) DeregisterTemp(sub, dir string) error {
	return errNotImplemented
}

// Dirs 返回子树已登记的临时目录。
func (g *Guard) Dirs(sub string) []string {
	return nil
}

// Drop 移除子树的账本。
func (g *Guard) Drop(sub string) error {
	return errNotImplemented
}

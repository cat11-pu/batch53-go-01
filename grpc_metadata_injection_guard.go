package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput     = errors.New("invalid input")
	ErrInvalidMetadata  = errors.New("invalid metadata")
	ErrReflectionDenied = errors.New("reflection access denied")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

// MetaConfig 定义入站元数据的预算与反射服务的放行范围。
type MetaConfig struct {
	MaxMetaBytes       int
	MaxBinHeaderBytes  int
	MaxHeaders         int
	ReflectionRoles    []string
	ReflectionServices []string
}

// Identity 是反射调用方的身份。
type Identity struct {
	Tenant  string
	Subject string
	Role    string
}

// MetadataVerdict 是一次元数据检查的结论。
type MetadataVerdict struct {
	Peer    string
	Key     string
	Bytes   int
	Allowed bool
	Reason  string
}

// MetaStats 是防护器的累计计数。
type MetaStats struct {
	Peers      int
	Calls      int
	Rejected   int
	Bytes      int
	Reflection int
}

// MetadataInjectionGuard 负责入站元数据的注入与预算防护。
type MetadataInjectionGuard struct {
	mu  sync.Mutex
	cfg MetaConfig
}

// NewMetadataInjectionGuard 按配置建立防护器。
func NewMetadataInjectionGuard(cfg MetaConfig) *MetadataInjectionGuard {
	return &MetadataInjectionGuard{cfg: cfg}
}

// Inspect 校验一次调用携带的全部元数据。
func (g *MetadataInjectionGuard) Inspect(md map[string][]string, peer string) (MetadataVerdict, error) {
	return MetadataVerdict{}, errNotImplemented
}

// AllowReflection 判断调用方能否访问反射服务。
func (g *MetadataInjectionGuard) AllowReflection(service string, caller Identity) error {
	return errNotImplemented
}

// ReflectionAllowed 是 AllowReflection 的只读形式。
func (g *MetadataInjectionGuard) ReflectionAllowed(service string, caller Identity) bool {
	return false
}

// SetBudget 设置来源地址的元数据总预算。
func (g *MetadataInjectionGuard) SetBudget(peer string, bytes int) error {
	return errNotImplemented
}

// Budget 返回来源地址的剩余预算，未设置时为 -1。
func (g *MetadataInjectionGuard) Budget(peer string) int {
	return 0
}

// RecordReject 记录一次被拒绝的检查结论。
func (g *MetadataInjectionGuard) RecordReject(verdict MetadataVerdict) error {
	return errNotImplemented
}

// Rejects 返回来源地址累计被记录的拒绝次数。
func (g *MetadataInjectionGuard) Rejects(peer string) int {
	return 0
}

// Snapshot 导出预算与计数。
func (g *MetadataInjectionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用快照重建状态。
func (g *MetadataInjectionGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats 返回累计计数。
func (g *MetadataInjectionGuard) Stats() MetaStats {
	return MetaStats{}
}

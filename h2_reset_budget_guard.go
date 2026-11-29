package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput    = errors.New("invalid input")
	ErrStreamLimit     = errors.New("stream limit reached")
	ErrResetBudget     = errors.New("reset budget exhausted")
	ErrTicketUnknown   = errors.New("stream ticket unknown")
	ErrTicketClosed    = errors.New("stream already closed")
	ErrConnNotFound    = errors.New("connection not found")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// GuardConfig 定义连接级与流级防护的上限。
type GuardConfig struct {
	MaxStreamsPerConn int
	ResetBudget       int
	Window            time.Duration
	MaxConns          int
	IdleTimeout       time.Duration
}

// StreamTicket 是打开一条流后返回的凭据，关闭与查询都以它为准。
type StreamTicket struct {
	ConnID   string
	StreamID uint32
	Peer     string
	OpenedAt time.Time
}

// Eviction 描述一次被驱逐的连接。
type Eviction struct {
	ConnID        string
	Peer          string
	Reason        string
	ActiveStreams int
}

// GuardStats 是防护器的累计计数。
type GuardStats struct {
	Conns           int
	ActiveStreams   int
	ResetsTotal     int
	RejectedStreams int
	Evictions       int
}

// ResetBudgetGuard 统计每条连接的重置速率与活跃流数。
type ResetBudgetGuard struct {
	mu  sync.Mutex
	cfg GuardConfig
}

// NewResetBudgetGuard 按配置建立防护器。
func NewResetBudgetGuard(cfg GuardConfig) *ResetBudgetGuard {
	return &ResetBudgetGuard{cfg: cfg}
}

// OpenStream 在连接上打开一条新流。
func (g *ResetBudgetGuard) OpenStream(connID string, streamID uint32, peer string) (StreamTicket, error) {
	return StreamTicket{}, errNotImplemented
}

// CloseStream 正常关闭一条流。
func (g *ResetBudgetGuard) CloseStream(ticket StreamTicket) error {
	return errNotImplemented
}

// ResetStream 记录一次对端发起的流重置。
func (g *ResetBudgetGuard) ResetStream(connID string, streamID uint32) error {
	return errNotImplemented
}

// Tick 推进逻辑时间并驱逐超预算或空闲的连接。
func (g *ResetBudgetGuard) Tick(now time.Time) []Eviction {
	return nil
}

// EvictConn 由运维主动断开一条连接。
func (g *ResetBudgetGuard) EvictConn(connID, reason string) error {
	return errNotImplemented
}

// ActiveStreams 返回连接上仍处于打开状态的流数。
func (g *ResetBudgetGuard) ActiveStreams(connID string) int {
	return 0
}

// ResetCount 返回连接在当前窗口内计入的重置次数。
func (g *ResetBudgetGuard) ResetCount(connID string) int {
	return 0
}

// IsOpen 判断某条流是否仍处于打开状态。
func (g *ResetBudgetGuard) IsOpen(connID string, streamID uint32) bool {
	return false
}

// Conns 返回当前被跟踪的连接标识，按字典序排列。
func (g *ResetBudgetGuard) Conns() []string {
	return nil
}

// Snapshot 导出预算窗口、活跃流与累计计数。
func (g *ResetBudgetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用快照重建状态。
func (g *ResetBudgetGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats 返回累计计数。
func (g *ResetBudgetGuard) Stats() GuardStats {
	return GuardStats{}
}

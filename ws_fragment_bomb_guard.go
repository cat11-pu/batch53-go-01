package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidInput        = errors.New("invalid input")
	ErrMessageLimit        = errors.New("message limit reached")
	ErrFragmentLimit       = errors.New("fragment limit exceeded")
	ErrMessageByteLimit    = errors.New("message byte limit exceeded")
	ErrExpansionLimit      = errors.New("expansion ratio exceeded")
	ErrMessageUnknown      = errors.New("message ticket unknown")
	ErrMessageClosed       = errors.New("message already finished")
	ErrConnNotFound        = errors.New("connection not found")
	ErrDecompressionFailed = errors.New("decompression failed")
	ErrInvalidSnapshot     = errors.New("invalid snapshot")
)

// BombConfig 定义单消息重组、分片数与解压膨胀的上限。
// DecompressSize 由接入层注入，返回一段压缩载荷解压后的字节数。
type BombConfig struct {
	MaxMessageBytes   int
	MaxFragments      int
	MaxExpansionRatio int
	MaxPendingPerConn int
	DecompressSize    func(payload []byte) (int, error)
}

// MessageTicket 标识一条正在重组的消息。
type MessageTicket struct {
	ID         uint64
	ConnID     string
	Opcode     byte
	Compressed bool
}

// Assembly 是一次分片追加后的重组视图。
type Assembly struct {
	ConnID    string
	Opcode    byte
	Bytes     int
	Fragments int
	Complete  bool
}

// ControlFrame 是穿插在数据分片之间的控制帧。
type ControlFrame struct {
	Opcode  byte
	Payload []byte
}

// AuditEvent 记录一次拦截、丢弃或中止。
type AuditEvent struct {
	ConnID string
	Kind   string
	Reason string
	Bytes  int
}

// BombStats 是防护器的累计计数。
type BombStats struct {
	ActiveMessages   int
	ReassembledBytes int
	RejectedMessages int
	ControlFrames    int
	AbortedMessages  int
}

// FragmentBombGuard 负责入站消息的重组预算与解压膨胀防护。
type FragmentBombGuard struct {
	mu  sync.Mutex
	cfg BombConfig
}

// NewFragmentBombGuard 按配置建立防护器。
func NewFragmentBombGuard(cfg BombConfig) *FragmentBombGuard {
	return &FragmentBombGuard{cfg: cfg}
}

// BeginMessage 为一条新消息登记重组上下文。
func (g *FragmentBombGuard) BeginMessage(connID string, opcode byte, compressed bool) (MessageTicket, error) {
	return MessageTicket{}, errNotImplemented
}

// AppendFrame 追加一个数据分片，fin 为真表示消息结束。
func (g *FragmentBombGuard) AppendFrame(ticket MessageTicket, payload []byte, fin bool) (Assembly, error) {
	return Assembly{}, errNotImplemented
}

// InterleaveControl 处理穿插在数据分片之间的控制帧。
func (g *FragmentBombGuard) InterleaveControl(connID string, frame ControlFrame) error {
	return errNotImplemented
}

// Abort 中止一条尚未完成的消息并记录原因。
func (g *FragmentBombGuard) Abort(ticket MessageTicket, reason string) error {
	return errNotImplemented
}

// CloseConn 断开连接并丢弃其全部未完成消息。
func (g *FragmentBombGuard) CloseConn(connID string, reason string) error {
	return errNotImplemented
}

// PendingMessages 返回连接上未完成消息的条数。
func (g *FragmentBombGuard) PendingMessages(connID string) int {
	return 0
}

// PendingBytes 返回连接上未完成消息已累计的解压后字节数。
func (g *FragmentBombGuard) PendingBytes(connID string) int {
	return 0
}

// AuditLog 按发生顺序返回审计事件。
func (g *FragmentBombGuard) AuditLog() []AuditEvent {
	return nil
}

// Snapshot 导出入站消息的重组状态与计数。
func (g *FragmentBombGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore 用快照重建状态。
func (g *FragmentBombGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats 返回累计计数。
func (g *FragmentBombGuard) Stats() BombStats {
	return BombStats{}
}

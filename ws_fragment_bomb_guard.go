package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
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

// messageState 是一条未完成消息的重组上下文。
type messageState struct {
	ticket    MessageTicket
	bytes     int
	wireBytes int
	fragments int
}

// connState 跟踪一条连接上的未完成消息。
type connState struct {
	messages map[uint64]*messageState
}

// FragmentBombGuard 负责入站消息的重组预算与解压膨胀防护。
type FragmentBombGuard struct {
	mu       sync.Mutex
	cfg      BombConfig
	nextID   uint64
	conns    map[string]*connState
	messages map[uint64]*messageState
	closed   map[uint64]struct{}
	audit    []AuditEvent
	stats    BombStats
}

// NewFragmentBombGuard 按配置建立防护器。
func NewFragmentBombGuard(cfg BombConfig) *FragmentBombGuard {
	return &FragmentBombGuard{
		cfg:      cfg,
		conns:    make(map[string]*connState),
		messages: make(map[uint64]*messageState),
		closed:   make(map[uint64]struct{}),
	}
}

// BeginMessage 为一条新消息登记重组上下文。
func (g *FragmentBombGuard) BeginMessage(connID string, opcode byte, compressed bool) (MessageTicket, error) {
	if connID == "" || (opcode != 0x1 && opcode != 0x2) {
		return MessageTicket{}, ErrInvalidInput
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	pending := 0
	if conn != nil {
		pending = len(conn.messages)
	}
	if g.cfg.MaxPendingPerConn > 0 && pending >= g.cfg.MaxPendingPerConn {
		return MessageTicket{}, ErrMessageLimit
	}

	g.nextID++
	ticket := MessageTicket{
		ID:         g.nextID,
		ConnID:     connID,
		Opcode:     opcode,
		Compressed: compressed,
	}
	msg := &messageState{ticket: ticket}
	if conn == nil {
		conn = &connState{messages: make(map[uint64]*messageState)}
		g.conns[connID] = conn
	}
	conn.messages[ticket.ID] = msg
	g.messages[ticket.ID] = msg
	return ticket, nil
}

// AppendFrame 追加一个数据分片，fin 为真表示消息结束。
func (g *FragmentBombGuard) AppendFrame(ticket MessageTicket, payload []byte, fin bool) (Assembly, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	msg, ok := g.messages[ticket.ID]
	if !ok {
		if _, done := g.closed[ticket.ID]; done {
			return Assembly{}, ErrMessageClosed
		}
		return Assembly{}, ErrMessageUnknown
	}

	if msg.fragments+1 > g.cfg.MaxFragments && g.cfg.MaxFragments > 0 {
		g.dropMessage(msg, "fragment-limit")
		return Assembly{}, ErrFragmentLimit
	}

	decompressed := len(payload)
	if msg.ticket.Compressed {
		if g.cfg.DecompressSize == nil {
			g.dropMessage(msg, "decompression-failed")
			return Assembly{}, ErrDecompressionFailed
		}
		size, err := g.cfg.DecompressSize(payload)
		if err != nil || size < 0 {
			g.dropMessage(msg, "decompression-failed")
			return Assembly{}, ErrDecompressionFailed
		}
		decompressed = size
	}

	newBytes := msg.bytes + decompressed
	if g.cfg.MaxMessageBytes > 0 && newBytes > g.cfg.MaxMessageBytes {
		g.dropMessage(msg, "message-byte-limit")
		return Assembly{}, ErrMessageByteLimit
	}

	newWire := msg.wireBytes + len(payload)
	if msg.ticket.Compressed && newWire > 0 && g.cfg.MaxExpansionRatio > 0 &&
		newBytes > g.cfg.MaxExpansionRatio*newWire {
		g.dropMessage(msg, "expansion-limit")
		return Assembly{}, ErrExpansionLimit
	}

	msg.fragments++
	msg.bytes = newBytes
	msg.wireBytes = newWire

	assembly := Assembly{
		ConnID:    msg.ticket.ConnID,
		Opcode:    msg.ticket.Opcode,
		Bytes:     msg.bytes,
		Fragments: msg.fragments,
		Complete:  fin,
	}

	if fin {
		g.stats.ReassembledBytes += msg.bytes
		g.removeMessage(msg)
		g.closed[msg.ticket.ID] = struct{}{}
	}
	return assembly, nil
}

// InterleaveControl 处理穿插在数据分片之间的控制帧。
func (g *FragmentBombGuard) InterleaveControl(connID string, frame ControlFrame) error {
	if connID == "" || (frame.Opcode != 0x8 && frame.Opcode != 0x9 && frame.Opcode != 0xA) {
		return ErrInvalidInput
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.conns[connID]; !ok {
		return ErrConnNotFound
	}
	g.stats.ControlFrames++
	return nil
}

// Abort 中止一条尚未完成的消息并记录原因。
func (g *FragmentBombGuard) Abort(ticket MessageTicket, reason string) error {
	if reason == "" {
		return ErrInvalidInput
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	msg, ok := g.messages[ticket.ID]
	if !ok {
		if _, done := g.closed[ticket.ID]; done {
			return ErrMessageClosed
		}
		return ErrMessageUnknown
	}

	bytes := msg.bytes
	g.removeMessage(msg)
	g.closed[msg.ticket.ID] = struct{}{}
	g.stats.AbortedMessages++
	g.audit = append(g.audit, AuditEvent{
		ConnID: msg.ticket.ConnID,
		Kind:   "abort",
		Reason: reason,
		Bytes:  bytes,
	})
	return nil
}

// CloseConn 断开连接并丢弃其全部未完成消息。
func (g *FragmentBombGuard) CloseConn(connID string, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn, ok := g.conns[connID]
	if !ok {
		return ErrConnNotFound
	}
	if reason == "" {
		reason = "conn-closed"
	}
	for _, msg := range conn.messages {
		g.dropMessage(msg, reason)
	}
	delete(g.conns, connID)
	return nil
}

// PendingMessages 返回连接上未完成消息的条数。
func (g *FragmentBombGuard) PendingMessages(connID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return 0
	}
	return len(conn.messages)
}

// PendingBytes 返回连接上未完成消息已累计的解压后字节数。
func (g *FragmentBombGuard) PendingBytes(connID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	conn, ok := g.conns[connID]
	if !ok {
		return 0
	}
	total := 0
	for _, msg := range conn.messages {
		total += msg.bytes
	}
	return total
}

// AuditLog 按发生顺序返回审计事件。
func (g *FragmentBombGuard) AuditLog() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	events := make([]AuditEvent, len(g.audit))
	copy(events, g.audit)
	return events
}

// snapshotMessage 是单条消息的可序列化视图。
type snapshotMessage struct {
	ID         uint64
	ConnID     string
	Opcode     byte
	Compressed bool
	Bytes      int
	WireBytes  int
	Fragments  int
}

// snapshotData 是防护器整体状态的可序列化视图。
type snapshotData struct {
	NextID   uint64
	Conns    []string
	Messages []snapshotMessage
	Closed   []uint64
	Audit    []AuditEvent
	Stats    BombStats
}

// Snapshot 导出入站消息的重组状态与计数。
func (g *FragmentBombGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := snapshotData{
		NextID:   g.nextID,
		Conns:    make([]string, 0, len(g.conns)),
		Messages: make([]snapshotMessage, 0, len(g.messages)),
		Closed:   make([]uint64, 0, len(g.closed)),
		Audit:    make([]AuditEvent, len(g.audit)),
		Stats:    g.stats,
	}
	for connID := range g.conns {
		data.Conns = append(data.Conns, connID)
	}
	for _, msg := range g.messages {
		data.Messages = append(data.Messages, snapshotMessage{
			ID:         msg.ticket.ID,
			ConnID:     msg.ticket.ConnID,
			Opcode:     msg.ticket.Opcode,
			Compressed: msg.ticket.Compressed,
			Bytes:      msg.bytes,
			WireBytes:  msg.wireBytes,
			Fragments:  msg.fragments,
		})
	}
	for id := range g.closed {
		data.Closed = append(data.Closed, id)
	}
	copy(data.Audit, g.audit)
	return json.Marshal(data)
}

// Restore 用快照重建状态。
func (g *FragmentBombGuard) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	conns := make(map[string]*connState, len(snap.Conns))
	for _, connID := range snap.Conns {
		if connID == "" {
			return ErrInvalidSnapshot
		}
		conns[connID] = &connState{messages: make(map[uint64]*messageState)}
	}
	messages := make(map[uint64]*messageState, len(snap.Messages))
	for _, sm := range snap.Messages {
		if sm.ID == 0 || sm.ConnID == "" {
			return ErrInvalidSnapshot
		}
		conn, ok := conns[sm.ConnID]
		if !ok {
			return ErrInvalidSnapshot
		}
		msg := &messageState{
			ticket: MessageTicket{
				ID:         sm.ID,
				ConnID:     sm.ConnID,
				Opcode:     sm.Opcode,
				Compressed: sm.Compressed,
			},
			bytes:     sm.Bytes,
			wireBytes: sm.WireBytes,
			fragments: sm.Fragments,
		}
		conn.messages[sm.ID] = msg
		messages[sm.ID] = msg
	}
	closed := make(map[uint64]struct{}, len(snap.Closed))
	for _, id := range snap.Closed {
		closed[id] = struct{}{}
	}

	g.nextID = snap.NextID
	g.conns = conns
	g.messages = messages
	g.closed = closed
	g.audit = append([]AuditEvent(nil), snap.Audit...)
	g.stats = BombStats{
		ReassembledBytes: snap.Stats.ReassembledBytes,
		RejectedMessages: snap.Stats.RejectedMessages,
		ControlFrames:    snap.Stats.ControlFrames,
		AbortedMessages:  snap.Stats.AbortedMessages,
	}
	return nil
}

// Stats 返回累计计数。
func (g *FragmentBombGuard) Stats() BombStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.ActiveMessages = len(g.messages)
	return stats
}

// removeMessage 从活动索引中摘除消息并释放连接占用，调用方必须持有 g.mu。
func (g *FragmentBombGuard) removeMessage(msg *messageState) {
	delete(g.messages, msg.ticket.ID)
	if conn, ok := g.conns[msg.ticket.ConnID]; ok {
		delete(conn.messages, msg.ticket.ID)
	}
}

// dropMessage 一次性回滚整条消息占用、累计拒绝计数并写入审计事件，调用方必须持有 g.mu。
func (g *FragmentBombGuard) dropMessage(msg *messageState, reason string) {
	bytes := msg.bytes
	connID := msg.ticket.ConnID
	g.removeMessage(msg)
	g.closed[msg.ticket.ID] = struct{}{}
	g.stats.RejectedMessages++
	g.audit = append(g.audit, AuditEvent{
		ConnID: connID,
		Kind:   "reject",
		Reason: reason,
		Bytes:  bytes,
	})
}

package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrStreamLimit     = errors.New("stream limit reached")
	ErrResetBudget     = errors.New("reset budget exhausted")
	ErrTicketUnknown   = errors.New("stream ticket unknown")
	ErrTicketClosed    = errors.New("stream already closed")
	ErrConnNotFound    = errors.New("connection not found")
	ErrConnLimit       = errors.New("connection limit reached")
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

type streamState struct {
	peer     string
	openedAt time.Time
	open     bool
}

type connState struct {
	peer         string
	lastActivity time.Time
	streams      map[uint32]*streamState
	active       int
	resets       []time.Time
	overBudget   bool
}

// ResetBudgetGuard 统计每条连接的重置速率与活跃流数。
type ResetBudgetGuard struct {
	mu  sync.Mutex
	cfg GuardConfig
	now time.Time

	conns           map[string]*connState
	resetsTotal     int
	rejectedStreams int
	evictions       int
}

// NewResetBudgetGuard 按配置建立防护器。
func NewResetBudgetGuard(cfg GuardConfig) *ResetBudgetGuard {
	return &ResetBudgetGuard{
		cfg:   cfg,
		conns: make(map[string]*connState),
	}
}

// OpenStream 在连接上打开一条新流。
func (g *ResetBudgetGuard) OpenStream(connID string, streamID uint32, peer string) (StreamTicket, error) {
	if connID == "" || peer == "" {
		return StreamTicket{}, ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[connID]
	if c != nil {
		if _, exists := c.streams[streamID]; exists {
			return StreamTicket{}, ErrInvalidInput
		}
	}
	if c == nil && len(g.conns) >= g.cfg.MaxConns {
		return StreamTicket{}, ErrConnLimit
	}
	active := 0
	if c != nil {
		active = c.active
	}
	if active >= g.cfg.MaxStreamsPerConn {
		g.rejectedStreams++
		return StreamTicket{}, ErrStreamLimit
	}

	if c == nil {
		c = &connState{
			peer:         peer,
			lastActivity: g.now,
			streams:      make(map[uint32]*streamState),
		}
		g.conns[connID] = c
	}
	c.lastActivity = g.now
	c.streams[streamID] = &streamState{
		peer:     peer,
		openedAt: g.now,
		open:     true,
	}
	c.active++

	return StreamTicket{
		ConnID:   connID,
		StreamID: streamID,
		Peer:     peer,
		OpenedAt: g.now,
	}, nil
}

// CloseStream 正常关闭一条流。
func (g *ResetBudgetGuard) CloseStream(ticket StreamTicket) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[ticket.ConnID]
	if c == nil {
		return ErrTicketUnknown
	}
	s := c.streams[ticket.StreamID]
	if s == nil {
		return ErrTicketUnknown
	}
	if !s.open {
		return ErrTicketClosed
	}

	s.open = false
	c.active--
	c.lastActivity = g.now
	return nil
}

// ResetStream 记录一次对端发起的流重置。
func (g *ResetBudgetGuard) ResetStream(connID string, streamID uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[connID]
	if c == nil {
		return ErrConnNotFound
	}
	c.lastActivity = g.now

	s := c.streams[streamID]
	if s == nil || !s.open {
		return nil
	}
	if c.overBudget {
		return ErrResetBudget
	}

	pruneResets(c, g.now, g.cfg.Window)
	if len(c.resets) >= g.cfg.ResetBudget {
		c.overBudget = true
		return ErrResetBudget
	}

	s.open = false
	c.active--
	c.resets = append(c.resets, g.now)
	g.resetsTotal++
	return nil
}

// Tick 推进逻辑时间并驱逐超预算或空闲的连接。
func (g *ResetBudgetGuard) Tick(now time.Time) []Eviction {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.now = now
	idleCutoff := now.Add(-g.cfg.IdleTimeout)
	evicted := make([]Eviction, 0)

	for connID, c := range g.conns {
		reason := ""
		switch {
		case c.overBudget:
			reason = "reset-budget"
		case c.lastActivity.Before(idleCutoff):
			reason = "idle"
		}
		if reason == "" {
			pruneResets(c, now, g.cfg.Window)
			continue
		}

		evicted = append(evicted, Eviction{
			ConnID:        connID,
			Peer:          c.peer,
			Reason:        reason,
			ActiveStreams: c.active,
		})
		delete(g.conns, connID)
		g.evictions++
	}

	sort.Slice(evicted, func(i, j int) bool {
		return evicted[i].ConnID < evicted[j].ConnID
	})
	return evicted
}

// EvictConn 由运维主动断开一条连接。
func (g *ResetBudgetGuard) EvictConn(connID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.conns[connID]; !ok {
		return ErrConnNotFound
	}
	delete(g.conns, connID)
	g.evictions++
	return nil
}

// ActiveStreams 返回连接上仍处于打开状态的流数。
func (g *ResetBudgetGuard) ActiveStreams(connID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[connID]
	if c == nil {
		return 0
	}
	return c.active
}

// ResetCount 返回连接在当前窗口内计入的重置次数。
func (g *ResetBudgetGuard) ResetCount(connID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[connID]
	if c == nil {
		return 0
	}
	pruneResets(c, g.now, g.cfg.Window)
	return len(c.resets)
}

// IsOpen 判断某条流是否仍处于打开状态。
func (g *ResetBudgetGuard) IsOpen(connID string, streamID uint32) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	c := g.conns[connID]
	if c == nil {
		return false
	}
	s := c.streams[streamID]
	return s != nil && s.open
}

// Conns 返回当前被跟踪的连接标识，按字典序排列。
func (g *ResetBudgetGuard) Conns() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	conns := make([]string, 0, len(g.conns))
	for connID := range g.conns {
		conns = append(conns, connID)
	}
	sort.Strings(conns)
	return conns
}

// Stats 返回累计计数。
func (g *ResetBudgetGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	active := 0
	for _, c := range g.conns {
		active += c.active
	}
	return GuardStats{
		Conns:           len(g.conns),
		ActiveStreams:   active,
		ResetsTotal:     g.resetsTotal,
		RejectedStreams: g.rejectedStreams,
		Evictions:       g.evictions,
	}
}

func pruneResets(c *connState, now time.Time, window time.Duration) {
	cutoff := now.Add(-window)
	kept := c.resets[:0]
	for _, ts := range c.resets {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	c.resets = kept
}

const snapshotVersion = 1

type snapshotDoc struct {
	Version         int            `json:"version"`
	Now             time.Time      `json:"now"`
	ResetsTotal     int            `json:"resets_total"`
	RejectedStreams int            `json:"rejected_streams"`
	Evictions       int            `json:"evictions"`
	Conns           []snapshotConn `json:"conns"`
}

type snapshotConn struct {
	ID           string           `json:"id"`
	Peer         string           `json:"peer"`
	LastActivity time.Time        `json:"last_activity"`
	OverBudget   bool             `json:"over_budget"`
	Resets       []time.Time      `json:"resets"`
	Streams      []snapshotStream `json:"streams"`
}

type snapshotStream struct {
	ID       uint32    `json:"id"`
	Peer     string    `json:"peer"`
	OpenedAt time.Time `json:"opened_at"`
	Open     bool      `json:"open"`
}

// Snapshot 导出预算窗口、活跃流与累计计数。
func (g *ResetBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	connIDs := make([]string, 0, len(g.conns))
	for connID := range g.conns {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)

	doc := snapshotDoc{
		Version:         snapshotVersion,
		Now:             g.now,
		ResetsTotal:     g.resetsTotal,
		RejectedStreams: g.rejectedStreams,
		Evictions:       g.evictions,
		Conns:           make([]snapshotConn, 0, len(connIDs)),
	}
	for _, connID := range connIDs {
		c := g.conns[connID]
		resets := append([]time.Time(nil), c.resets...)
		sort.Slice(resets, func(i, j int) bool {
			return resets[i].Before(resets[j])
		})

		streamIDs := make([]uint32, 0, len(c.streams))
		for streamID := range c.streams {
			streamIDs = append(streamIDs, streamID)
		}
		sort.Slice(streamIDs, func(i, j int) bool {
			return streamIDs[i] < streamIDs[j]
		})
		streams := make([]snapshotStream, 0, len(streamIDs))
		for _, streamID := range streamIDs {
			s := c.streams[streamID]
			streams = append(streams, snapshotStream{
				ID:       streamID,
				Peer:     s.peer,
				OpenedAt: s.openedAt,
				Open:     s.open,
			})
		}

		doc.Conns = append(doc.Conns, snapshotConn{
			ID:           connID,
			Peer:         c.peer,
			LastActivity: c.lastActivity,
			OverBudget:   c.overBudget,
			Resets:       resets,
			Streams:      streams,
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore 用快照重建状态。
func (g *ResetBudgetGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if doc.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if doc.ResetsTotal < 0 || doc.RejectedStreams < 0 || doc.Evictions < 0 {
		return ErrInvalidSnapshot
	}

	conns := make(map[string]*connState, len(doc.Conns))
	for _, sc := range doc.Conns {
		if sc.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := conns[sc.ID]; exists {
			return ErrInvalidSnapshot
		}

		c := &connState{
			peer:         sc.Peer,
			lastActivity: sc.LastActivity,
			streams:      make(map[uint32]*streamState, len(sc.Streams)),
			resets:       append([]time.Time(nil), sc.Resets...),
			overBudget:   sc.OverBudget,
		}
		for _, ss := range sc.Streams {
			if _, exists := c.streams[ss.ID]; exists {
				return ErrInvalidSnapshot
			}
			c.streams[ss.ID] = &streamState{
				peer:     ss.Peer,
				openedAt: ss.OpenedAt,
				open:     ss.Open,
			}
			if ss.Open {
				c.active++
			}
		}
		conns[sc.ID] = c
	}

	g.mu.Lock()
	g.now = doc.Now
	g.conns = conns
	g.resetsTotal = doc.ResetsTotal
	g.rejectedStreams = doc.RejectedStreams
	g.evictions = doc.Evictions
	g.mu.Unlock()
	return nil
}

package task

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidInput     = errors.New("invalid input")
	ErrInvalidMetadata  = errors.New("invalid metadata")
	ErrReflectionDenied = errors.New("reflection access denied")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

const noPeerBudget = -1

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
	mu  sync.RWMutex
	cfg MetaConfig

	peers map[string]*peerState
	seen  map[string]struct{}
	stats MetaStats
}

type peerState struct {
	Limit   int
	Used    int
	Rejects int
}

type snapshotData struct {
	Peers map[string]*peerState
	Seen  map[string]struct{}
	Stats MetaStats
}

// NewMetadataInjectionGuard 按配置建立防护器。
func NewMetadataInjectionGuard(cfg MetaConfig) *MetadataInjectionGuard {
	return &MetadataInjectionGuard{
		cfg:   cfg,
		peers: make(map[string]*peerState),
		seen:  make(map[string]struct{}),
	}
}

// Inspect 校验一次调用携带的全部元数据。
func (g *MetadataInjectionGuard) Inspect(md map[string][]string, peer string) (MetadataVerdict, error) {
	if peer == "" {
		return MetadataVerdict{}, ErrInvalidInput
	}

	keys := make([]string, 0, len(md))
	for key := range md {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	verdict := MetadataVerdict{Peer: peer}
	total := 0

	for index, rawKey := range keys {
		if g.cfg.MaxHeaders > 0 && index >= g.cfg.MaxHeaders {
			verdict.Key = strings.ToLower(rawKey)
			verdict.Bytes = total
			verdict.Reason = "too-many-headers"
			return verdict, ErrInvalidMetadata
		}

		key := strings.ToLower(rawKey)
		if !validKey(key) {
			verdict.Key = key
			verdict.Bytes = total
			verdict.Reason = "invalid-key"
			return verdict, ErrInvalidMetadata
		}

		binaryHeader := strings.HasSuffix(key, "-bin")
		for _, value := range md[rawKey] {
			size := len(value)
			if containsControlChar(value) {
				verdict.Key = key
				verdict.Bytes = total
				verdict.Reason = "control-char"
				return verdict, ErrInvalidMetadata
			}

			if binaryHeader {
				decoded, err := base64.StdEncoding.DecodeString(value)
				if err != nil {
					verdict.Key = key
					verdict.Bytes = total
					verdict.Reason = "invalid-bin"
					return verdict, ErrInvalidMetadata
				}
				size = len(decoded)
				if g.cfg.MaxBinHeaderBytes >= 0 && size > g.cfg.MaxBinHeaderBytes {
					verdict.Key = key
					verdict.Bytes = total
					verdict.Reason = "bin-too-large"
					return verdict, ErrInvalidMetadata
				}
			}

			total += size
			if g.cfg.MaxMetaBytes >= 0 && total > g.cfg.MaxMetaBytes {
				verdict.Key = key
				verdict.Bytes = total
				verdict.Reason = "call-budget"
				return verdict, ErrInvalidMetadata
			}
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.peers[peer]
	if state == nil {
		state = &peerState{Limit: noPeerBudget}
		g.peers[peer] = state
	}
	if state.Limit != noPeerBudget && state.Used+total > state.Limit {
		verdict.Key = ""
		verdict.Bytes = total
		verdict.Reason = "peer-budget"
		return verdict, ErrInvalidMetadata
	}

	state.Used += total
	g.seen[peer] = struct{}{}
	g.stats.Peers = len(g.seen)
	g.stats.Calls++
	g.stats.Bytes += total

	verdict.Bytes = total
	verdict.Allowed = true
	return verdict, nil
}

// AllowReflection 判断调用方能否访问反射服务。
func (g *MetadataInjectionGuard) AllowReflection(service string, caller Identity) error {
	g.mu.Lock()
	g.stats.Reflection++
	g.mu.Unlock()

	if service == "" || caller.Subject == "" {
		return ErrInvalidInput
	}

	if !contains(g.cfg.ReflectionServices, service) || !contains(g.cfg.ReflectionRoles, caller.Role) {
		return ErrReflectionDenied
	}
	return nil
}

// ReflectionAllowed 是 AllowReflection 的只读形式。
func (g *MetadataInjectionGuard) ReflectionAllowed(service string, caller Identity) bool {
	if service == "" || caller.Subject == "" {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return contains(g.cfg.ReflectionServices, service) && contains(g.cfg.ReflectionRoles, caller.Role)
}

// SetBudget 设置来源地址的元数据总预算。
func (g *MetadataInjectionGuard) SetBudget(peer string, bytes int) error {
	if peer == "" || bytes < 0 {
		return ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.peers[peer]
	if state == nil {
		state = &peerState{Limit: noPeerBudget}
		g.peers[peer] = state
	}
	state.Limit = bytes
	return nil
}

// Budget 返回来源地址的剩余预算，未设置时为 -1。
func (g *MetadataInjectionGuard) Budget(peer string) int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state := g.peers[peer]
	if state == nil || state.Limit == noPeerBudget {
		return noPeerBudget
	}
	return state.Limit - state.Used
}

// RecordReject 记录一次被拒绝的检查结论。
func (g *MetadataInjectionGuard) RecordReject(verdict MetadataVerdict) error {
	if verdict.Allowed {
		return ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.peers[verdict.Peer]
	if state == nil {
		state = &peerState{Limit: noPeerBudget}
		g.peers[verdict.Peer] = state
	}
	state.Rejects++
	g.stats.Rejected++
	return nil
}

// Rejects 返回来源地址累计被记录的拒绝次数。
func (g *MetadataInjectionGuard) Rejects(peer string) int {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state := g.peers[peer]
	if state == nil {
		return 0
	}
	return state.Rejects
}

// Snapshot 导出预算与计数。
func (g *MetadataInjectionGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	peers := make(map[string]*peerState, len(g.peers))
	for peer, state := range g.peers {
		copied := *state
		peers[peer] = &copied
	}
	seen := make(map[string]struct{}, len(g.seen))
	for peer := range g.seen {
		seen[peer] = struct{}{}
	}

	data, err := json.Marshal(snapshotData{Peers: peers, Seen: seen, Stats: g.stats})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore 用快照重建状态。
func (g *MetadataInjectionGuard) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Peers == nil || snap.Seen == nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.peers = snap.Peers
	g.seen = snap.Seen
	g.stats = snap.Stats
	return nil
}

// Stats 返回累计计数。
func (g *MetadataInjectionGuard) Stats() MetaStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.stats
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

func containsControlChar(value string) bool {
	return strings.ContainsAny(value, "\r\n\x00")
}

func contains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

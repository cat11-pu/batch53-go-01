package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"
)

var (
	ErrCookieMismatch  = errors.New("cookie mismatch")
	ErrSlotExpired     = errors.New("slot expired")
	ErrHalfOpenFull    = errors.New("half-open table full")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrSnapshotCorrupt = errors.New("snapshot corrupt")
)

// CookieConfig 描述密钥、时间槽与半开表边界。
type CookieConfig struct {
	Secret      string
	SlotWidth   time.Duration
	MaxSlots    int
	MaxHalfOpen int
	HalfOpenTTL time.Duration
}

// HalfOpenEntry 是一条半开连接台账。
type HalfOpenEntry struct {
	Src     netip.AddrPort
	Seen    time.Time
	Expires time.Time
	Cookies int
}

// CookieState 是可持久化的校验器状态。
type CookieState struct {
	Rotations int
	HalfOpen  []HalfOpenEntry
}

// Verifier 以无状态方式生成与校验 SYN cookie。
type Verifier = SynCookie

// SynCookie 负责 cookie 生成、校验、时间槽轮换与半开表维护。
type SynCookie struct {
	cfg       CookieConfig
	mu        sync.RWMutex
	rotations int
	lastSlot  int64
	hasSlot   bool
	halfOpen  map[netip.AddrPort]HalfOpenEntry
	initErr   error
}

// NewVerifier 使用给定配置构造校验器。
func NewVerifier(cfg CookieConfig) *Verifier {
	v := &SynCookie{
		cfg:      cfg,
		halfOpen: make(map[netip.AddrPort]HalfOpenEntry),
	}
	if cfg.SlotWidth <= 0 || cfg.MaxHalfOpen < 0 || cfg.HalfOpenTTL <= 0 {
		v.initErr = ErrInvalidConfig
	}
	return v
}

// Limits 返回构造时的配置。
func (v *SynCookie) Limits() CookieConfig {
	return v.cfg
}

// Issue 为给定五元组生成一个 SYN cookie。
func (v *SynCookie) Issue(src, dst netip.AddrPort, seq uint32, now time.Time) uint32 {
	return v.mint(slotOf(now, v.cfg.SlotWidth), src, dst, seq)
}

// Verify 校验对端回送的 ack 是否与 cookie 匹配。
func (v *SynCookie) Verify(src, dst netip.AddrPort, seq, ack uint32, now time.Time) (bool, error) {
	v.mu.RLock()
	if v.initErr != nil {
		v.mu.RUnlock()
		return false, v.initErr
	}
	v.mu.RUnlock()

	current := slotOf(now, v.cfg.SlotWidth)
	tag := byte(ack)
	var slot int64
	switch {
	case byte(current) == tag:
		slot = current
	case byte(current-1) == tag:
		slot = current - 1
	default:
		return false, ErrSlotExpired
	}
	if v.mint(slot, src, dst, seq) != ack {
		return false, ErrCookieMismatch
	}
	return true, nil
}

// Rotate 按时间槽推进密钥环。
func (v *SynCookie) Rotate(now time.Time) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.initErr != nil {
		return v.initErr
	}
	slot := v.seedSlotLocked(now)
	if slot > v.lastSlot {
		v.rotations += int(slot - v.lastSlot)
		v.lastSlot = slot
	}
	return nil
}

// Track 把源地址记入半开连接表。
func (v *SynCookie) Track(src netip.AddrPort, now time.Time) error {
	if !src.IsValid() {
		return ErrInvalidConfig
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.initErr != nil {
		return v.initErr
	}
	v.seedSlotLocked(now)
	entry, ok := v.halfOpen[src]
	if ok {
		entry.Seen = now
		entry.Expires = now.Add(v.cfg.HalfOpenTTL)
		entry.Cookies++
		v.halfOpen[src] = entry
		return nil
	}
	if len(v.halfOpen) >= v.cfg.MaxHalfOpen {
		return ErrHalfOpenFull
	}
	v.halfOpen[src] = HalfOpenEntry{
		Src:     src,
		Seen:    now,
		Expires: now.Add(v.cfg.HalfOpenTTL),
		Cookies: 1,
	}
	return nil
}

// Reap 回收过期的半开连接并返回条数。
func (v *SynCookie) Reap(now time.Time) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	reaped := 0
	for src, entry := range v.halfOpen {
		if !entry.Expires.After(now) {
			delete(v.halfOpen, src)
			reaped++
		}
	}
	return reaped
}

// HalfOpen 报告源地址是否在半开表中。
func (v *SynCookie) HalfOpen(src netip.AddrPort) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	_, ok := v.halfOpen[src]
	return ok
}

// Pending 返回半开表条目数。
func (v *SynCookie) Pending() int {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.halfOpen)
}

// Snapshot 返回轮换计数与半开表快照。
func (v *SynCookie) Snapshot() (CookieState, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.initErr != nil {
		return CookieState{}, v.initErr
	}
	entries := make([]HalfOpenEntry, 0, len(v.halfOpen))
	for _, entry := range v.halfOpen {
		entries = append(entries, entry)
	}
	return CookieState{
		Rotations: v.rotations,
		HalfOpen:  entries,
	}, nil
}

// Restore 用快照恢复轮换计数与半开表。
func (v *SynCookie) Restore(s CookieState) error {
	if s.Rotations < 0 {
		return ErrSnapshotCorrupt
	}
	table := make(map[netip.AddrPort]HalfOpenEntry, len(s.HalfOpen))
	for _, entry := range s.HalfOpen {
		if !entry.Src.IsValid() {
			return ErrSnapshotCorrupt
		}
		table[entry.Src] = entry
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.rotations = s.Rotations
	v.halfOpen = table
	v.hasSlot = false
	return nil
}

// slotOf 计算指定时刻所在的时间槽编号。
func slotOf(now time.Time, width time.Duration) int64 {
	return now.UnixNano() / int64(width)
}

// seedSlotLocked 在首个带时间戳的操作上建立时间槽基线，返回当前槽编号。
func (v *SynCookie) seedSlotLocked(now time.Time) int64 {
	slot := slotOf(now, v.cfg.SlotWidth)
	if !v.hasSlot {
		v.lastSlot = slot
		v.hasSlot = true
	}
	return slot
}

// mint 使用槽密钥对五元组派生确定性的 32 位 cookie，低 8 位携带槽标识。
func (v *SynCookie) mint(slot int64, src, dst netip.AddrPort, seq uint32) uint32 {
	mac := hmac.New(sha256.New, []byte(v.cfg.Secret))
	var slotBytes [8]byte
	binary.BigEndian.PutUint64(slotBytes[:], uint64(slot))
	mac.Write(slotBytes[:])
	mac.Write(addrPortBytes(src))
	mac.Write(addrPortBytes(dst))
	var seqBytes [4]byte
	binary.BigEndian.PutUint32(seqBytes[:], seq)
	mac.Write(seqBytes[:])
	sum := mac.Sum(nil)
	cookie := binary.BigEndian.Uint32(sum[:4]) &^ uint32(0xff)
	cookie |= uint32(byte(slot))
	if cookie == 0 {
		cookie = binary.BigEndian.Uint32(sum[4:8]) &^ uint32(0xff)
		cookie |= uint32(byte(slot))
	}
	return cookie
}

// addrPortBytes 将 AddrPort 编码为定长的规范字节串（区分 IPv4/IPv6）。
func addrPortBytes(ap netip.AddrPort) []byte {
	addr := ap.Addr()
	if addr.Is4() {
		buf := make([]byte, 0, 4+2+1)
		buf = append(buf, 4)
		ip4 := addr.As4()
		buf = append(buf, ip4[:]...)
		buf = binary.BigEndian.AppendUint16(buf, ap.Port())
		return buf
	}
	buf := make([]byte, 0, 16+2+1)
	buf = append(buf, 6)
	ip16 := addr.As16()
	buf = append(buf, ip16[:]...)
	buf = binary.BigEndian.AppendUint16(buf, ap.Port())
	return buf
}

package task

import (
	"errors"
	"net/netip"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
type Verifier struct {
	cfg CookieConfig
}

// NewVerifier 使用给定配置构造校验器。
func NewVerifier(cfg CookieConfig) *Verifier {
	return &Verifier{cfg: cfg}
}

// Limits 返回构造时的配置。
func (v *Verifier) Limits() CookieConfig {
	return CookieConfig{}
}

// Issue 为给定五元组生成一个 SYN cookie。
func (v *Verifier) Issue(src, dst netip.AddrPort, seq uint32, now time.Time) uint32 {
	return 0
}

// Verify 校验对端回送的 ack 是否与 cookie 匹配。
func (v *Verifier) Verify(src, dst netip.AddrPort, seq, ack uint32, now time.Time) (bool, error) {
	return false, errNotImplemented
}

// Rotate 按时间槽推进密钥环。
func (v *Verifier) Rotate(now time.Time) error {
	return errNotImplemented
}

// Track 把源地址记入半开连接表。
func (v *Verifier) Track(src netip.AddrPort, now time.Time) error {
	return errNotImplemented
}

// Reap 回收过期的半开连接并返回条数。
func (v *Verifier) Reap(now time.Time) int {
	return 0
}

// HalfOpen 报告源地址是否在半开表中。
func (v *Verifier) HalfOpen(src netip.AddrPort) bool {
	return false
}

// Pending 返回半开表条目数。
func (v *Verifier) Pending() int {
	return 0
}

// Snapshot 返回轮换计数与半开表快照。
func (v *Verifier) Snapshot() (CookieState, error) {
	return CookieState{}, errNotImplemented
}

// Restore 用快照恢复轮换计数与半开表。
func (v *Verifier) Restore(s CookieState) error {
	return errNotImplemented
}

package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrInvalidSegment   = errors.New("invalid segment")
	ErrDuplicateSegment = errors.New("duplicate segment")
	ErrActiveExists     = errors.New("active segment already exists")
	ErrChainBroken      = errors.New("digest chain broken")
	ErrUnknownSegment   = errors.New("unknown segment")
	ErrDigestMismatch   = errors.New("digest mismatch")
	ErrNotOldest        = errors.New("segment is not the oldest")
	ErrActiveSegment    = errors.New("segment is active")
	ErrNoActiveSegment  = errors.New("no active segment")

	errTamperedSegment = errors.Join(ErrDigestMismatch, ErrChainBroken)
)

// SegmentMeta describes one rotated log segment.
type SegmentMeta struct {
	ID         string
	Path       string
	Bytes      int64
	CreatedAt  time.Time
	Digest     string
	PrevDigest string
	Active     bool
	Tampered   bool
}

// RetentionPolicy carries the three retention bounds.
type RetentionPolicy struct {
	MaxAgeDays  int
	MaxBytes    int64
	MaxSegments int
}

// RotationStats counts rotation and verification activity.
type RotationStats struct {
	Segments       int
	Rotations      uint64
	Deleted        uint64
	Verifications  uint64
	TamperDetected uint64
	Rejects        uint64
}

// LogRotationGuard enforces retention and digest anchoring.
type LogRotationGuard struct {
	mu       sync.RWMutex
	cfg      RetentionPolicy
	segments []SegmentMeta
	index    map[string]int
	stats    RotationStats
}

// NewLogRotationGuard builds a guard with the given retention policy.
func NewLogRotationGuard(cfg RetentionPolicy) *LogRotationGuard {
	return &LogRotationGuard{
		cfg:   cfg,
		index: make(map[string]int),
	}
}

// RegisterSegment appends one segment to the digest chain.
func (g *LogRotationGuard) RegisterSegment(seg SegmentMeta) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if seg.ID == "" || seg.Path == "" || seg.Bytes < 0 {
		return g.rejectLocked(ErrInvalidSegment)
	}
	if _, ok := g.index[seg.ID]; ok {
		return g.rejectLocked(ErrDuplicateSegment)
	}
	if seg.Active && g.activeIndexLocked() >= 0 {
		return g.rejectLocked(ErrActiveExists)
	}

	prevDigest := ""
	if n := len(g.segments); n > 0 {
		prevDigest = g.segments[n-1].Digest
	}
	if seg.PrevDigest != prevDigest {
		return g.rejectLocked(ErrChainBroken)
	}

	if g.index == nil {
		g.index = make(map[string]int)
	}
	g.segments = append(g.segments, seg)
	g.index[seg.ID] = len(g.segments) - 1
	g.stats.Segments = len(g.segments)
	return nil
}

// Rotate applies retention and returns deleted segment IDs.
func (g *LogRotationGuard) Rotate(now time.Time) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.activeIndexLocked() < 0 {
		return nil, ErrNoActiveSegment
	}

	g.stats.Rotations++
	deleted := make([]string, 0)

	for g.retentionExceededLocked(now) {
		idx := g.oldestDeletableIndexLocked()
		if idx < 0 {
			break
		}
		if g.hasTamperedThroughLocked(idx) {
			g.stats.Deleted += uint64(len(deleted))
			return deleted, errTamperedSegment
		}

		deleted = append(deleted, g.segments[idx].ID)
		g.removeAtLocked(idx)
	}

	g.stats.Deleted += uint64(len(deleted))
	return deleted, nil
}

// Verify checks a segment digest against the registered value.
func (g *LogRotationGuard) Verify(segID string, digest string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	idx, ok := g.index[segID]
	if !ok {
		return g.rejectLocked(ErrUnknownSegment)
	}
	if g.segments[idx].Digest != digest {
		g.segments[idx].Tampered = true
		g.stats.TamperDetected++
		return g.rejectLocked(ErrDigestMismatch)
	}

	g.stats.Verifications++
	return nil
}

// Delete removes the oldest segment after chain checks.
func (g *LogRotationGuard) Delete(segID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	idx, ok := g.index[segID]
	if !ok {
		return g.rejectLocked(ErrUnknownSegment)
	}
	if g.segments[idx].Active {
		return g.rejectLocked(ErrActiveSegment)
	}
	if idx != 0 {
		return g.rejectLocked(ErrNotOldest)
	}
	if g.hasTamperedThroughLocked(idx) {
		return g.rejectLocked(errTamperedSegment)
	}

	g.removeAtLocked(idx)
	g.stats.Deleted++
	return nil
}

// SetRetention replaces the three retention bounds.
func (g *LogRotationGuard) SetRetention(days, bytes, segments int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = RetentionPolicy{
		MaxAgeDays:  days,
		MaxBytes:    int64(bytes),
		MaxSegments: segments,
	}
	return nil
}

// Segments returns a copy of the segment chain in registration order.
func (g *LogRotationGuard) Segments() []SegmentMeta {
	g.mu.RLock()
	defer g.mu.RUnlock()

	out := make([]SegmentMeta, len(g.segments))
	copy(out, g.segments)
	return out
}

// ActiveSegment returns the ID of the active segment.
func (g *LogRotationGuard) ActiveSegment() string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if idx := g.activeIndexLocked(); idx >= 0 {
		return g.segments[idx].ID
	}
	return ""
}

// Snapshot serialises the chain, retention policy and counters.
func (g *LogRotationGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state := snapshotState{
		Version:  1,
		Policy:   g.cfg,
		Segments: append([]SegmentMeta(nil), g.segments...),
		Stats:    g.stats,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("snapshot log rotation guard: %w", err)
	}
	return data, nil
}

// Restore loads a previously captured state.
func (g *LogRotationGuard) Restore(data []byte) error {
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("restore log rotation guard: %w", err)
	}
	if state.Version != 1 {
		return fmt.Errorf("restore log rotation guard: unsupported snapshot version %d", state.Version)
	}
	if err := validateSnapshot(state); err != nil {
		return err
	}

	index := make(map[string]int, len(state.Segments))
	for i, seg := range state.Segments {
		index[seg.ID] = i
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = state.Policy
	g.segments = append([]SegmentMeta(nil), state.Segments...)
	g.index = index
	g.stats = state.Stats
	return nil
}

// Stats returns a copy of the counters.
func (g *LogRotationGuard) Stats() RotationStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.stats
}

type snapshotState struct {
	Version  int             `json:"version"`
	Policy   RetentionPolicy `json:"policy"`
	Segments []SegmentMeta   `json:"segments"`
	Stats    RotationStats   `json:"stats"`
}

func validateSnapshot(state snapshotState) error {
	seen := make(map[string]struct{}, len(state.Segments))
	activeSeen := false
	for i, seg := range state.Segments {
		if seg.ID == "" || seg.Path == "" || seg.Bytes < 0 {
			return fmt.Errorf("restore log rotation guard: invalid segment at index %d", i)
		}
		if _, exists := seen[seg.ID]; exists {
			return fmt.Errorf("restore log rotation guard: duplicate segment %q", seg.ID)
		}
		seen[seg.ID] = struct{}{}

		if seg.Active {
			if activeSeen {
				return errors.New("restore log rotation guard: multiple active segments")
			}
			activeSeen = true
		}
		if i > 0 && seg.PrevDigest != state.Segments[i-1].Digest {
			return fmt.Errorf("restore log rotation guard: broken chain at segment %q", seg.ID)
		}
	}
	if state.Stats.Segments != len(state.Segments) {
		return errors.New("restore log rotation guard: segment count does not match chain")
	}
	return nil
}

func (g *LogRotationGuard) rejectLocked(err error) error {
	g.stats.Rejects++
	return err
}

func (g *LogRotationGuard) activeIndexLocked() int {
	for i := range g.segments {
		if g.segments[i].Active {
			return i
		}
	}
	return -1
}

func (g *LogRotationGuard) oldestDeletableIndexLocked() int {
	for i := range g.segments {
		if !g.segments[i].Active {
			return i
		}
	}
	return -1
}

func (g *LogRotationGuard) hasTamperedThroughLocked(last int) bool {
	for i := 0; i <= last; i++ {
		if g.segments[i].Tampered {
			return true
		}
	}
	return false
}

func (g *LogRotationGuard) removeAtLocked(idx int) {
	g.segments = append(g.segments[:idx], g.segments[idx+1:]...)
	g.rebuildIndexLocked()
	g.stats.Segments = len(g.segments)
}

func (g *LogRotationGuard) rebuildIndexLocked() {
	index := make(map[string]int, len(g.segments))
	for i := range g.segments {
		index[g.segments[i].ID] = i
	}
	g.index = index
}

func (g *LogRotationGuard) retentionExceededLocked(now time.Time) bool {
	if g.cfg.MaxSegments >= 0 && len(g.segments) > g.cfg.MaxSegments {
		return true
	}

	if g.cfg.MaxAgeDays >= 0 {
		for _, seg := range g.segments {
			if now.After(seg.CreatedAt.AddDate(0, 0, g.cfg.MaxAgeDays)) {
				return true
			}
		}
	}

	if g.cfg.MaxBytes >= 0 {
		var total int64
		for _, seg := range g.segments {
			if total > g.cfg.MaxBytes || seg.Bytes > g.cfg.MaxBytes-total {
				return true
			}
			total += seg.Bytes
		}
	}

	return false
}

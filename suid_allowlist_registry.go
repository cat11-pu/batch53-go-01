package task

import (
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Errors reported by the registry.
var (
	ErrBadPath      = errors.New("path is not absolute")
	ErrBadIdentity  = errors.New("device or inode is zero")
	ErrBadDigest    = errors.New("digest is empty")
	ErrBadEntry     = errors.New("entry timestamps are inconsistent")
	ErrEntryExists  = errors.New("entry already registered")
	ErrEntryUnknown = errors.New("entry unknown")
	ErrEntryRevoked = errors.New("entry already revoked")
	ErrCapacity     = errors.New("registry capacity reached")
	ErrEpochRegress = errors.New("epoch moved backwards")
	ErrStateInvalid = errors.New("state invalid")
)

// Decision reasons.
const (
	ReasonOK       = "ok"
	ReasonUnknown  = "unknown path"
	ReasonRevoked  = "revoked"
	ReasonExpired  = "expired"
	ReasonEpoch    = "epoch changed"
	ReasonIdentity = "device or inode mismatch"
	ReasonDigest   = "digest mismatch"
	ReasonUsed     = "single use already spent"
)

// Flip kinds reported by ScanDelta.
const (
	FlipAppeared       = "appeared"
	FlipVanished       = "vanished"
	FlipModeFlipped    = "mode_flip"
	FlipIdentityChange = "identity_change"
)

// SuidEntry is one allowlisted setuid or setgid binary.
type SuidEntry struct {
	Path      string
	Dev       uint64
	Ino       uint64
	Digest    string
	Mode      uint32
	Epoch     uint64
	GrantedAt time.Time
	ExpiresAt time.Time
	Once      bool
	Uses      int
	Revoked   bool
	RevokedAt time.Time
	Expired   bool
}

// Decision is the outcome of one privilege check.
type Decision struct {
	Allowed bool
	Reason  string
	Epoch   uint64
	Entry   SuidEntry
}

// Flip is one difference between the registry and a fresh scan.
type Flip struct {
	Path string
	Kind string
	Prev uint32
	Cur  uint32
}

// Config bounds the registry.
type Config struct {
	MaxEntries int
}

// Registry keeps the allowlisted setuid and setgid entries.
type Registry struct {
	cfg     Config
	mu      sync.RWMutex
	entries map[string]SuidEntry
	version uint64
	epoch   uint64
}

// NewRegistry creates an empty registry at epoch 1.
func NewRegistry(cfg Config) *Registry {
	return &Registry{
		cfg:     cfg,
		entries: make(map[string]SuidEntry),
		epoch:   1,
	}
}

// Register adds one entry and returns the new version.
func (r *Registry) Register(e SuidEntry) (uint64, error) {
	if !filepath.IsAbs(e.Path) {
		return 0, ErrBadPath
	}
	if e.Dev == 0 || e.Ino == 0 {
		return 0, ErrBadIdentity
	}
	if e.Digest == "" {
		return 0, ErrBadDigest
	}
	if !e.ExpiresAt.IsZero() && !e.ExpiresAt.After(e.GrantedAt) {
		return 0, ErrBadEntry
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.entries[e.Path]; ok {
		return 0, ErrEntryExists
	}
	if len(r.entries) >= r.cfg.MaxEntries {
		return 0, ErrCapacity
	}

	e.Epoch = r.epoch
	e.Uses = 0
	e.Revoked = false
	e.RevokedAt = time.Time{}
	e.Expired = false
	if err := r.storeLocked(e); err != nil {
		return 0, err
	}
	return r.version, nil
}

// Revoke marks one entry as no longer usable.
func (r *Registry) Revoke(path string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.entries[path]
	if !ok {
		return ErrEntryUnknown
	}
	if e.Revoked {
		return ErrEntryRevoked
	}
	e.Revoked = true
	e.RevokedAt = at
	return r.storeLocked(e)
}

// Check decides whether one binary may run with elevated privileges.
func (r *Registry) Check(path string, dev, ino uint64, digest string) (Decision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	dec := Decision{Epoch: r.epoch}
	e, ok := r.entries[path]
	if !ok {
		dec.Reason = ReasonUnknown
		return dec, nil
	}

	dec.Entry = e
	switch {
	case e.Revoked:
		dec.Reason = ReasonRevoked
		return dec, nil
	case e.Expired:
		dec.Reason = ReasonExpired
		return dec, nil
	case e.Epoch != r.epoch:
		dec.Reason = ReasonEpoch
		return dec, nil
	case e.Dev != dev || e.Ino != ino:
		dec.Reason = ReasonIdentity
		return dec, nil
	case e.Digest != digest:
		dec.Reason = ReasonDigest
		return dec, nil
	case e.Once && e.Uses >= 1:
		dec.Reason = ReasonUsed
		return dec, nil
	}

	e.Uses++
	if err := r.storeLocked(e); err != nil {
		return Decision{}, err
	}
	dec.Allowed = true
	dec.Reason = ReasonOK
	dec.Entry = e
	return dec, nil
}

// ScanDelta compares a fresh scan against the registry.
func (r *Registry) ScanDelta(found []SuidEntry) []Flip {
	r.mu.Lock()
	defer r.mu.Unlock()

	scanned := make(map[string]SuidEntry, len(found))
	for _, e := range found {
		if _, exists := scanned[e.Path]; !exists {
			scanned[e.Path] = e
		}
	}

	flips := make([]Flip, 0)
	for path, cur := range r.entries {
		next, ok := scanned[path]
		if !ok {
			flips = append(flips, Flip{
				Path: path,
				Kind: FlipVanished,
				Prev: cur.Mode,
			})
			continue
		}
		switch {
		case cur.Dev != next.Dev || cur.Ino != next.Ino:
			flips = append(flips, Flip{
				Path: path,
				Kind: FlipIdentityChange,
				Prev: cur.Mode,
				Cur:  next.Mode,
			})
		case cur.Mode != next.Mode:
			flips = append(flips, Flip{
				Path: path,
				Kind: FlipModeFlipped,
				Prev: cur.Mode,
				Cur:  next.Mode,
			})
		}
	}
	for path, next := range scanned {
		if _, ok := r.entries[path]; ok {
			continue
		}
		flips = append(flips, Flip{
			Path: path,
			Kind: FlipAppeared,
			Cur:  next.Mode,
		})
	}

	sort.Slice(flips, func(i, j int) bool {
		return flips[i].Path < flips[j].Path
	})
	if len(flips) > 0 {
		r.version++
	}
	return flips
}

// SetEpoch moves the registry to a new incarnation.
func (r *Registry) SetEpoch(epoch uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if epoch < r.epoch {
		return ErrEpochRegress
	}
	if epoch == r.epoch {
		return nil
	}
	r.epoch = epoch
	r.version++
	return nil
}

// Expire marks the entries whose deadline has passed.
func (r *Registry) Expire(now time.Time) []SuidEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	expired := make([]SuidEntry, 0)
	for path, e := range r.entries {
		if e.Revoked || e.Expired || e.ExpiresAt.IsZero() || e.ExpiresAt.After(now) {
			continue
		}
		e.Expired = true
		r.entries[path] = e
		expired = append(expired, e)
	}
	if len(expired) == 0 {
		return expired
	}
	for _, e := range expired {
		stored, ok := r.entries[e.Path]
		if !ok || stored != e {
			return []SuidEntry{}
		}
	}
	r.version++
	sort.Slice(expired, func(i, j int) bool {
		return expired[i].Path < expired[j].Path
	})
	return expired
}

// Snapshot returns the entries sorted by path plus the current epoch.
func (r *Registry) Snapshot() ([]SuidEntry, uint64) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sortedEntriesLocked(), r.epoch
}

// Restore replaces the entries and the epoch with a snapshot.
func (r *Registry) Restore(entries []SuidEntry, epoch uint64) error {
	if epoch < 1 {
		return ErrStateInvalid
	}
	if len(entries) > r.cfg.MaxEntries {
		return ErrStateInvalid
	}

	next := make(map[string]SuidEntry, len(entries))
	for _, e := range entries {
		if !filepath.IsAbs(e.Path) {
			return ErrStateInvalid
		}
		if e.Dev == 0 || e.Ino == 0 {
			return ErrStateInvalid
		}
		if e.Digest == "" {
			return ErrStateInvalid
		}
		if !e.ExpiresAt.IsZero() && !e.ExpiresAt.After(e.GrantedAt) {
			return ErrStateInvalid
		}
		if e.Epoch > epoch {
			return ErrStateInvalid
		}
		if _, exists := next[e.Path]; exists {
			return ErrStateInvalid
		}
		next[e.Path] = e
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = next
	r.epoch = epoch
	r.version++
	return nil
}

// Version reports the monotonic write version of the registry.
func (r *Registry) Version() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.version
}

// Epoch reports the current incarnation.
func (r *Registry) Epoch() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.epoch
}

// Lookup returns one entry by path.
func (r *Registry) Lookup(path string) (SuidEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[path]
	return e, ok
}

// Entries lists all entries sorted by path.
func (r *Registry) Entries() []SuidEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sortedEntriesLocked()
}

// storeLocked persists one entry, verifies the read-back, then advances the
// shared write version. The caller must hold r.mu for writing.
func (r *Registry) storeLocked(e SuidEntry) error {
	r.entries[e.Path] = e
	stored, ok := r.entries[e.Path]
	if !ok || stored != e {
		return ErrStateInvalid
	}
	r.version++
	return nil
}

// sortedEntriesLocked returns a sorted copy. The caller must hold r.mu.
func (r *Registry) sortedEntriesLocked() []SuidEntry {
	entries := make([]SuidEntry, 0, len(r.entries))
	for _, e := range r.entries {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	return entries
}

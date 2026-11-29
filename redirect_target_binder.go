package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrEmptyTarget   = errors.New("empty target")
	ErrTargetTooLong = errors.New("target too long")
	ErrBadTarget     = errors.New("bad target")
	ErrBadBase       = errors.New("bad base target")
	ErrUnsafeScheme  = errors.New("unsafe scheme")
	ErrInvalidHop    = errors.New("invalid hop")
	ErrBadHopCount   = errors.New("bad hop count")
	ErrTooManyHops   = errors.New("too many hops")
	ErrInvalidEntry  = errors.New("invalid allow entry")
	ErrSetFull       = errors.New("allow set full")
	ErrStaleSet      = errors.New("stale allow set")
	ErrStaleState    = errors.New("stale chain state")
)

// Hop is one parsed redirect target.
type Hop struct {
	Scheme     string
	Host       string
	Port       int
	Path       string
	Query      string
	UserInfo   string
	Raw        string
	Depth      int
	Generation uint64
}

// AllowEntry is one same-site entry of the redirect allow list.
type AllowEntry struct {
	Host   string
	Scheme string
	Prefix string
}

// Set is a versioned allow list handed to Check and Load.
type Set struct {
	Version uint64
	Entries []AllowEntry
}

// Verdict reports whether a hop may be followed.
type Verdict struct {
	Allowed bool
	Version uint64
	Reason  string
}

// ChainState is a point-in-time copy of the redirect chain.
type ChainState struct {
	Generation uint64
	Resolved   int
	Hops       []Hop
	Version    uint64
	Entries    []AllowEntry
}

// Option configures a Binder.
type Option func(*binderConfig)

type binderConfig struct {
	maxHops        int
	maxTargetBytes int
	cacheSize      int
	maxEntries     int
}

// Binder resolves redirect targets and decides whether a hop stays on site.
type Binder struct {
	cfg binderConfig
}

// NewBinder builds a binder with the supplied options applied.
func NewBinder(opts ...Option) *Binder {
	return &Binder{}
}

// WithMaxHops bounds how many redirects one chain may follow.
func WithMaxHops(n int) Option {
	return func(c *binderConfig) {}
}

// WithMaxTargetBytes bounds the length of one target string.
func WithMaxTargetBytes(n int) Option {
	return func(c *binderConfig) {}
}

// WithCacheSize bounds how many normalized bases are remembered.
func WithCacheSize(n int) Option {
	return func(c *binderConfig) {}
}

// WithMaxEntries bounds how many allow entries one set may hold.
func WithMaxEntries(n int) Option {
	return func(c *binderConfig) {}
}

// Parse turns one raw target string into a Hop.
func (b *Binder) Parse(raw string) (Hop, error) {
	return Hop{}, errNotImplemented
}

// Resolve joins a reference against a base target.
func (b *Binder) Resolve(base, ref string) (Hop, error) {
	return Hop{}, errNotImplemented
}

// Check decides whether a hop stays inside the allow list.
func (b *Binder) Check(h Hop, allow Set) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Location renders the hop as a Location header value.
func (b *Binder) Location(h Hop) (string, error) {
	return "", errNotImplemented
}

// Follow advances the chain by n hops and stops at the configured limit.
func (b *Binder) Follow(h Hop, n int) (Hop, error) {
	return Hop{}, errNotImplemented
}

// Load swaps the active allow list in one step.
func (b *Binder) Load(allow Set) error {
	return errNotImplemented
}

// Snapshot copies the redirect chain state.
func (b *Binder) Snapshot() (ChainState, error) {
	return ChainState{}, errNotImplemented
}

// Restore replaces the chain state with a previous snapshot.
func (b *Binder) Restore(st ChainState) error {
	return errNotImplemented
}

// Version reports the active allow list version.
func (b *Binder) Version() uint64 {
	return 0
}

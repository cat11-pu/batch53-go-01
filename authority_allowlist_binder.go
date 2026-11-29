package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrBadRequestLine    = errors.New("bad request line")
	ErrMissingHost       = errors.New("missing host")
	ErrDuplicateHost     = errors.New("duplicate host")
	ErrAuthorityConflict = errors.New("authority conflicts with host header")
	ErrInvalidAuthority  = errors.New("invalid authority")
	ErrInvalidTenant     = errors.New("invalid tenant")
	ErrTenantMismatch    = errors.New("tenant mismatch")
	ErrInvalidEntry      = errors.New("invalid allow entry")
	ErrSetFull           = errors.New("allow set full")
	ErrStaleSet          = errors.New("stale allow set")
	ErrStaleState        = errors.New("stale binder state")
)

// Authority is the host authority carried by a request line and Host header.
type Authority struct {
	Scheme     string
	Host       string
	Port       int
	Path       string
	Tenant     string
	Absolute   bool
	Generation uint64
}

// SetEntry is one allowed authority entry.
type SetEntry struct {
	Host   string
	Port   int
	Prefix string
}

// Set is a versioned allow list handed to Check and Load.
type Set struct {
	Version uint64
	Entries []SetEntry
}

// Tenant ties a request authority to one customer domain.
type Tenant struct {
	ID     string
	Domain string
	Port   int
}

// Verdict reports whether an authority passed the allow list.
type Verdict struct {
	Allowed bool
	Version uint64
	Reason  string
}

// SetState is a point-in-time copy of the active allow list.
type SetState struct {
	Version    uint64
	Entries    []SetEntry
	Generation uint64
}

// Option configures a Binder.
type Option func(*binderConfig)

type binderConfig struct {
	defaultPort     int
	maxEntries      int
	maxWildcardDeps int
}

// Binder normalizes request authorities and decides them against a tenant set.
type Binder struct {
	cfg binderConfig
}

// NewBinder builds a binder with the supplied options applied.
func NewBinder(opts ...Option) *Binder {
	return &Binder{}
}

// WithDefaultPort sets the port assumed when neither host nor scheme supplies one.
func WithDefaultPort(p int) Option {
	return func(c *binderConfig) {}
}

// WithMaxEntries bounds how many allow entries one set may hold.
func WithMaxEntries(n int) Option {
	return func(c *binderConfig) {}
}

// WithMaxWildcardDepth bounds how many labels a wildcard entry may cover.
func WithMaxWildcardDepth(d int) Option {
	return func(c *binderConfig) {}
}

// Parse turns a request line into the authority it carries.
func (b *Binder) Parse(line string) (Authority, error) {
	return Authority{}, errNotImplemented
}

// WithHost attaches the Host header value to an authority.
func (b *Binder) WithHost(a Authority, host string) (Authority, error) {
	return Authority{}, errNotImplemented
}

// Normalize lowercases the host, strips the trailing dot and fills the port.
func (b *Binder) Normalize(a Authority) (Authority, error) {
	return Authority{}, errNotImplemented
}

// Bind attaches the tenant once the authority matches its domain.
func (b *Binder) Bind(a Authority, t Tenant) (Authority, error) {
	return Authority{}, errNotImplemented
}

// Check decides an authority against a versioned allow set.
func (b *Binder) Check(a Authority, set Set) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Canonical renders the host and non-default port.
func (b *Binder) Canonical(a Authority) (string, error) {
	return "", errNotImplemented
}

// Load swaps the active allow set in one step.
func (b *Binder) Load(set Set) error {
	return errNotImplemented
}

// Snapshot copies the active allow set.
func (b *Binder) Snapshot() (SetState, error) {
	return SetState{}, errNotImplemented
}

// Restore replaces the active allow set with a previous snapshot.
func (b *Binder) Restore(st SetState) error {
	return errNotImplemented
}

// Version reports the active allow set version.
func (b *Binder) Version() uint64 {
	return 0
}

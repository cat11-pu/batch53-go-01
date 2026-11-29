package task

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

var (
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

const (
	defaultMaxEntries       = 1024
	defaultMaxWildcardDepth = 1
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

type binderState struct {
	version    uint64
	generation uint64
	entries    []SetEntry
}

// Binder normalizes request authorities and decides them against a tenant set.
type Binder struct {
	cfg   binderConfig
	state atomic.Pointer[binderState]
	mu    sync.Mutex
}

// NewBinder builds a binder with the supplied options applied.
func NewBinder(opts ...Option) *Binder {
	b := &Binder{
		cfg: binderConfig{
			maxEntries:      defaultMaxEntries,
			maxWildcardDeps: defaultMaxWildcardDepth,
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&b.cfg)
		}
	}
	if b.cfg.maxEntries < 0 {
		b.cfg.maxEntries = 0
	}
	if b.cfg.maxWildcardDeps < 0 {
		b.cfg.maxWildcardDeps = 0
	}
	b.state.Store(&binderState{})
	return b
}

// WithDefaultPort sets the port assumed when neither host nor scheme supplies one.
func WithDefaultPort(p int) Option {
	return func(c *binderConfig) {
		c.defaultPort = p
	}
}

// WithMaxEntries bounds how many allow entries one set may hold.
func WithMaxEntries(n int) Option {
	return func(c *binderConfig) {
		c.maxEntries = n
	}
}

// WithMaxWildcardDepth bounds how many labels a wildcard entry may cover.
func WithMaxWildcardDepth(d int) Option {
	return func(c *binderConfig) {
		c.maxWildcardDeps = d
	}
}

// Parse turns a request line into the authority it carries.
func (b *Binder) Parse(line string) (Authority, error) {
	parts := strings.Split(line, " ")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || !validHTTPVersion(parts[2]) {
		return Authority{}, ErrBadRequestLine
	}

	target := parts[1]
	if strings.HasPrefix(target, "/") {
		return Authority{Path: target}, nil
	}

	a, err := parseAbsoluteTarget(target)
	if err != nil {
		return Authority{}, ErrBadRequestLine
	}
	return a, nil
}

// WithHost attaches the Host header value to an authority.
func (b *Binder) WithHost(a Authority, host string) (Authority, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return Authority{}, ErrMissingHost
	}
	if strings.Contains(host, ",") {
		return Authority{}, ErrDuplicateHost
	}

	parsedHost, port, hasPort, err := splitAuthority(host)
	if err != nil {
		return Authority{}, ErrInvalidAuthority
	}

	if a.Absolute && a.Host != "" {
		candidate := a
		candidate.Host = parsedHost
		if hasPort {
			candidate.Port = port
		}
		normalizedAuthority, authorityErr := b.Normalize(a)
		normalizedCandidate, candidateErr := b.Normalize(candidate)
		if authorityErr != nil {
			return Authority{}, authorityErr
		}
		if candidateErr != nil {
			return Authority{}, candidateErr
		}
		if normalizedAuthority.Host != normalizedCandidate.Host ||
			normalizedAuthority.Port != normalizedCandidate.Port {
			return Authority{}, ErrAuthorityConflict
		}
		return a, nil
	}

	a.Host = parsedHost
	if hasPort {
		a.Port = port
	}
	return a, nil
}

// Normalize lowercases the host, strips the trailing dot and fills the port.
func (b *Binder) Normalize(a Authority) (Authority, error) {
	scheme := strings.ToLower(strings.TrimSpace(a.Scheme))
	if strings.ContainsAny(scheme, "/\\ \t\r\n") {
		return Authority{}, ErrInvalidAuthority
	}

	host, err := normalizeHost(a.Host)
	if err != nil {
		return Authority{}, ErrInvalidAuthority
	}
	if a.Port < 0 || a.Port > 65535 {
		return Authority{}, ErrInvalidAuthority
	}

	port := a.Port
	if port == 0 {
		if p := schemeDefaultPort(scheme); p != 0 {
			port = p
		} else if b.cfg.defaultPort != 0 {
			if b.cfg.defaultPort < 1 || b.cfg.defaultPort > 65535 {
				return Authority{}, ErrInvalidAuthority
			}
			port = b.cfg.defaultPort
		}
	}

	a.Scheme = scheme
	a.Host = host
	a.Port = port
	return a, nil
}

// Bind attaches the tenant once the authority matches its domain.
func (b *Binder) Bind(a Authority, t Tenant) (Authority, error) {
	if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.Domain) == "" {
		return Authority{}, ErrInvalidTenant
	}
	if t.Port < 0 || t.Port > 65535 {
		return Authority{}, ErrInvalidTenant
	}

	normalized, err := b.Normalize(a)
	if err != nil {
		return Authority{}, err
	}
	domain, err := normalizeDomain(t.Domain)
	if err != nil {
		return Authority{}, ErrInvalidTenant
	}

	host := normalized.Host
	if host != domain && !strings.HasSuffix(host, "."+domain) {
		return Authority{}, ErrTenantMismatch
	}
	if t.Port != 0 && normalized.Port != t.Port {
		return Authority{}, ErrTenantMismatch
	}

	normalized.Tenant = t.ID
	return normalized, nil
}

// Check decides an authority against a versioned allow set.
func (b *Binder) Check(a Authority, set Set) (Verdict, error) {
	current := b.state.Load()
	if current == nil || set.Version != current.version {
		return Verdict{}, ErrStaleSet
	}

	normalized, err := b.Normalize(a)
	if err != nil {
		return Verdict{}, err
	}

	verdict := Verdict{Version: current.version, Reason: "no matching entry"}
	for _, entry := range current.entries {
		if entry.Port != 0 && entry.Port != normalized.Port {
			continue
		}
		if entry.Prefix != "" && !strings.HasPrefix(normalized.Path, entry.Prefix) {
			continue
		}
		if b.hostMatches(normalized.Host, entry.Host) {
			verdict.Allowed = true
			verdict.Reason = "matched allow entry"
			break
		}
	}
	return verdict, nil
}

// Canonical renders the host and non-default port.
func (b *Binder) Canonical(a Authority) (string, error) {
	normalized, err := b.Normalize(a)
	if err != nil {
		return "", err
	}

	port := normalized.Port
	if port == 0 {
		return normalized.Host, nil
	}
	if p := schemeDefaultPort(normalized.Scheme); p != 0 && port == p {
		return normalized.Host, nil
	}
	if normalized.Scheme == "" && b.cfg.defaultPort == port {
		return normalized.Host, nil
	}
	return normalized.Host + ":" + strconv.Itoa(port), nil
}

// Load swaps the active allow set in one step.
func (b *Binder) Load(set Set) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	current := b.state.Load()
	if current == nil {
		current = &binderState{}
	}
	if set.Version <= current.version {
		return ErrStaleSet
	}
	if len(set.Entries) > b.cfg.maxEntries {
		return ErrSetFull
	}

	entries, err := b.prepareEntries(set.Entries)
	if err != nil {
		return err
	}
	b.state.Store(&binderState{
		version:    set.Version,
		generation: current.generation + 1,
		entries:    entries,
	})
	return nil
}

// Snapshot copies the active allow set.
func (b *Binder) Snapshot() (SetState, error) {
	current := b.state.Load()
	if current == nil {
		return SetState{}, nil
	}
	return SetState{
		Version:    current.version,
		Entries:    cloneEntries(current.entries),
		Generation: current.generation,
	}, nil
}

// Restore replaces the active allow set with a previous snapshot.
func (b *Binder) Restore(st SetState) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	current := b.state.Load()
	if current == nil {
		current = &binderState{}
	}
	if st.Generation > current.generation {
		return ErrStaleState
	}
	if len(st.Entries) > b.cfg.maxEntries {
		return ErrSetFull
	}

	entries, err := b.prepareEntries(st.Entries)
	if err != nil {
		return err
	}
	b.state.Store(&binderState{
		version:    st.Version,
		generation: st.Generation,
		entries:    entries,
	})
	return nil
}

// Version reports the active allow set version.
func (b *Binder) Version() uint64 {
	current := b.state.Load()
	if current == nil {
		return 0
	}
	return current.version
}

func (b *Binder) prepareEntries(entries []SetEntry) ([]SetEntry, error) {
	prepared := make([]SetEntry, 0, len(entries))
	for _, entry := range entries {
		host, err := normalizeEntryHost(entry.Host)
		if err != nil {
			return nil, ErrInvalidEntry
		}
		if entry.Port < 0 || entry.Port > 65535 {
			return nil, ErrInvalidEntry
		}
		if entry.Prefix != "" && !strings.HasPrefix(entry.Prefix, "/") {
			return nil, ErrInvalidEntry
		}
		prepared = append(prepared, SetEntry{
			Host:   host,
			Port:   entry.Port,
			Prefix: entry.Prefix,
		})
	}
	return prepared, nil
}

func (b *Binder) hostMatches(host, pattern string) bool {
	if !strings.HasPrefix(pattern, "*.") {
		return host == pattern
	}
	if b.cfg.maxWildcardDeps <= 0 {
		return false
	}

	suffix := pattern[1:]
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	labels := strings.TrimSuffix(host, suffix)
	if labels == "" {
		return false
	}
	depth := strings.Count(labels, ".") + 1
	return depth <= b.cfg.maxWildcardDeps
}

func cloneEntries(entries []SetEntry) []SetEntry {
	if entries == nil {
		return nil
	}
	cloned := make([]SetEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func validHTTPVersion(version string) bool {
	if !strings.HasPrefix(version, "HTTP/1.") {
		return false
	}
	minor := version[len("HTTP/1."):]
	if minor == "" {
		return false
	}
	for _, r := range minor {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func parseAbsoluteTarget(target string) (Authority, error) {
	schemeEnd := strings.Index(target, "://")
	if schemeEnd <= 0 {
		return Authority{}, ErrBadRequestLine
	}
	scheme := target[:schemeEnd]
	if !validScheme(scheme) {
		return Authority{}, ErrBadRequestLine
	}

	rest := target[schemeEnd+3:]
	if rest == "" || strings.Contains(rest, "#") {
		return Authority{}, ErrBadRequestLine
	}

	authorityEnd := len(rest)
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		authorityEnd = i
	}
	rawAuthority := rest[:authorityEnd]
	if rawAuthority == "" || strings.Contains(rawAuthority, "@") {
		return Authority{}, ErrBadRequestLine
	}

	host, port, _, err := splitAuthority(rawAuthority)
	if err != nil {
		return Authority{}, ErrBadRequestLine
	}

	path := rest[authorityEnd:]
	if path == "" {
		path = "/"
	} else if path[0] == '?' {
		path = "/" + path
	}

	return Authority{
		Scheme:   strings.ToLower(scheme),
		Host:     host,
		Port:     port,
		Path:     path,
		Absolute: true,
	}, nil
}

func validScheme(scheme string) bool {
	for i, r := range scheme {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case i > 0 && r >= '0' && r <= '9':
		case i > 0 && (r == '+' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return scheme != ""
}

func splitAuthority(authority string) (host string, port int, hasPort bool, err error) {
	if authority == "" || strings.ContainsAny(authority, " \t\r\n/\\@,") {
		return "", 0, false, ErrInvalidAuthority
	}

	if strings.HasPrefix(authority, "[") {
		closeBracket := strings.IndexByte(authority, ']')
		if closeBracket < 0 {
			return "", 0, false, ErrInvalidAuthority
		}
		host = authority[:closeBracket+1]
		if closeBracket == len(authority)-1 {
			return host, 0, false, nil
		}
		if authority[closeBracket+1] != ':' {
			return "", 0, false, ErrInvalidAuthority
		}
		port, err = parsePort(authority[closeBracket+2:])
		if err != nil {
			return "", 0, false, err
		}
		return host, port, true, nil
	}

	if strings.ContainsAny(authority, "[]") {
		return "", 0, false, ErrInvalidAuthority
	}
	colonCount := strings.Count(authority, ":")
	switch colonCount {
	case 0:
		return authority, 0, false, nil
	case 1:
		colon := strings.LastIndexByte(authority, ':')
		host = authority[:colon]
		if host == "" {
			return "", 0, false, ErrInvalidAuthority
		}
		port, err = parsePort(authority[colon+1:])
		if err != nil {
			return "", 0, false, err
		}
		return host, port, true, nil
	default:
		return "", 0, false, ErrInvalidAuthority
	}
}

func parsePort(raw string) (int, error) {
	if raw == "" {
		return 0, ErrInvalidAuthority
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, ErrInvalidAuthority
		}
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, ErrInvalidAuthority
	}
	return port, nil
}

func schemeDefaultPort(scheme string) int {
	switch strings.ToLower(scheme) {
	case "http":
		return 80
	case "https":
		return 443
	default:
		return 0
	}
}

func normalizeDomain(raw string) (string, error) {
	if strings.Contains(raw, ":") {
		return "", ErrInvalidAuthority
	}
	return normalizeHost(raw)
}

func normalizeEntryHost(raw string) (string, error) {
	if raw == "" {
		return "", ErrInvalidEntry
	}
	if strings.HasPrefix(raw, "*.") {
		rest := raw[2:]
		if rest == "" || strings.Contains(rest, "*") {
			return "", ErrInvalidEntry
		}
		host, err := normalizeDomain(rest)
		if err != nil || net.ParseIP(strings.Trim(host, "[]")) != nil {
			return "", ErrInvalidEntry
		}
		return "*." + host, nil
	}
	if strings.Contains(raw, "*") {
		return "", ErrInvalidEntry
	}
	return normalizeHost(raw)
}

func normalizeHost(raw string) (string, error) {
	if raw == "" {
		return "", ErrInvalidAuthority
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return r == '/' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return "", ErrInvalidAuthority
	}

	if strings.HasPrefix(raw, "[") {
		if !strings.HasSuffix(raw, "]") {
			return "", ErrInvalidAuthority
		}
		literal := raw[1 : len(raw)-1]
		if !strings.Contains(literal, ":") {
			return "", ErrInvalidAuthority
		}
		ip := net.ParseIP(literal)
		if ip == nil {
			return "", ErrInvalidAuthority
		}
		canonical := ip.String()
		if !strings.Contains(canonical, ":") {
			canonical = strings.ToLower(literal)
		}
		return "[" + canonical + "]", nil
	}
	if strings.ContainsAny(raw, "[]:") {
		return "", ErrInvalidAuthority
	}

	host := mapIDNDots(raw)
	host = strings.TrimRight(host, ".")
	if host == "" {
		return "", ErrInvalidAuthority
	}
	host = strings.ToLower(host)
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}

	labels := strings.Split(host, ".")
	for i, label := range labels {
		if label == "" {
			return "", ErrInvalidAuthority
		}
		encoded, err := normalizeLabel(label)
		if err != nil {
			return "", ErrInvalidAuthority
		}
		labels[i] = encoded
	}
	host = strings.Join(labels, ".")
	if len(host) > 253 {
		return "", ErrInvalidAuthority
	}
	return host, nil
}

func normalizeLabel(label string) (string, error) {
	if label == "" {
		return "", ErrInvalidAuthority
	}

	hasNonASCII := false
	for _, r := range label {
		if r > unicode.MaxASCII {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		for _, r := range label {
			if !isASCIIHostRune(r) {
				return "", ErrInvalidAuthority
			}
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrInvalidAuthority
		}
		return label, nil
	}

	encoded, err := punycodeEncode(label)
	if err != nil {
		return "", ErrInvalidAuthority
	}
	encoded = "xn--" + encoded
	if len(encoded) > 63 {
		return "", ErrInvalidAuthority
	}
	return encoded, nil
}

func isASCIIHostRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
}

func mapIDNDots(host string) string {
	var builder strings.Builder
	builder.Grow(len(host))
	for _, r := range host {
		switch r {
		case '\u3002', '\uff0e', '\uff61':
			builder.WriteByte('.')
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

const (
	punyBase        = 36
	punyTMin        = 1
	punyTMax        = 26
	punySkew        = 38
	punyDamp        = 700
	punyInitialBias = 72
	punyInitialN    = 128
)

func punycodeEncode(label string) (string, error) {
	input := []rune(label)
	output := make([]byte, 0, len(label)+8)
	for _, r := range input {
		if r < 0x80 {
			output = append(output, byte(r))
		}
	}

	basic := len(output)
	handled := basic
	if basic > 0 {
		output = append(output, '-')
	}

	n := punyInitialN
	delta := 0
	bias := punyInitialBias
	for handled < len(input) {
		next := int(^uint(0) >> 1)
		for _, r := range input {
			if int(r) >= n && int(r) < next {
				next = int(r)
			}
		}
		if next == int(^uint(0)>>1) {
			return "", ErrInvalidAuthority
		}
		if next-n > (int(^uint(0)>>1)-delta)/(handled+1) {
			return "", ErrInvalidAuthority
		}
		delta += (next - n) * (handled + 1)
		n = next

		for _, r := range input {
			if int(r) < n {
				delta++
				if delta < 0 {
					return "", ErrInvalidAuthority
				}
			}
			if int(r) != n {
				continue
			}

			q := delta
			for k := punyBase; ; k += punyBase {
				t := punyThreshold(k, bias)
				if q < t {
					break
				}
				output = append(output, punyDigit(t+(q-t)%(punyBase-t)))
				q = (q - t) / (punyBase - t)
			}
			output = append(output, punyDigit(q))
			bias = punyAdapt(delta, handled+1, handled == basic)
			delta = 0
			handled++
		}
		delta++
		n++
	}
	return string(output), nil
}

func punyThreshold(k, bias int) int {
	if k <= bias+punyTMin {
		return punyTMin
	}
	if k >= bias+punyTMax {
		return punyTMax
	}
	return k - bias
}

func punyAdapt(delta, numPoints int, first bool) int {
	if first {
		delta /= punyDamp
	} else {
		delta /= 2
	}
	delta += delta / numPoints
	k := 0
	for delta > ((punyBase-punyTMin)*punyTMax)/2 {
		delta /= punyBase - punyTMin
		k += punyBase
	}
	return k + (punyBase-punyTMin+1)*delta/(delta+punySkew)
}

func punyDigit(digit int) byte {
	if digit < 26 {
		return byte('a' + digit)
	}
	return byte('0' + digit - 26)
}

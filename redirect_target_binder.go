package task

import (
	"container/list"
	"errors"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

var (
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

const (
	defaultMaxHops        = 5
	defaultMaxTargetBytes = 4 << 10
	defaultCacheSize      = 128
	defaultMaxEntries     = 1024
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

type binderState struct {
	version    uint64
	generation uint64
	entries    []AllowEntry
}

type baseRecord struct {
	hop Hop
	url *url.URL
}

type cacheItem struct {
	key    string
	record baseRecord
}

// Binder resolves redirect targets and decides whether a hop stays on site.
type Binder struct {
	cfg binderConfig

	mu         sync.RWMutex
	state      *binderState
	resolved   int
	chain      []Hop
	baseCache  map[string]*list.Element
	cacheOrder *list.List
	cacheEpoch uint64
}

// NewBinder builds a binder with the supplied options applied.
func NewBinder(opts ...Option) *Binder {
	b := &Binder{
		cfg: binderConfig{
			maxHops:        defaultMaxHops,
			maxTargetBytes: defaultMaxTargetBytes,
			cacheSize:      defaultCacheSize,
			maxEntries:     defaultMaxEntries,
		},
		state:      &binderState{},
		baseCache:  make(map[string]*list.Element),
		cacheOrder: list.New(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&b.cfg)
		}
	}
	if b.cfg.maxHops < 0 {
		b.cfg.maxHops = 0
	}
	if b.cfg.maxTargetBytes < 0 {
		b.cfg.maxTargetBytes = 0
	}
	if b.cfg.cacheSize < 0 {
		b.cfg.cacheSize = 0
	}
	if b.cfg.maxEntries < 0 {
		b.cfg.maxEntries = 0
	}
	return b
}

// WithMaxHops bounds how many redirects one chain may follow.
func WithMaxHops(n int) Option {
	return func(c *binderConfig) {
		c.maxHops = n
	}
}

// WithMaxTargetBytes bounds the length of one target string.
func WithMaxTargetBytes(n int) Option {
	return func(c *binderConfig) {
		c.maxTargetBytes = n
	}
}

// WithCacheSize bounds how many normalized bases are remembered.
func WithCacheSize(n int) Option {
	return func(c *binderConfig) {
		c.cacheSize = n
	}
}

// WithMaxEntries bounds how many allow entries one set may hold.
func WithMaxEntries(n int) Option {
	return func(c *binderConfig) {
		c.maxEntries = n
	}
}

// Parse turns one raw target string into a Hop.
func (b *Binder) Parse(raw string) (Hop, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	h, err := parseTarget(raw, b.cfg.maxTargetBytes)
	if err != nil {
		return Hop{}, err
	}
	h.Generation = b.state.generation
	return h, nil
}

// Resolve joins a reference against a base target.
func (b *Binder) Resolve(base, ref string) (Hop, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.baseLocked(base)
	if !ok {
		var err error
		record, err = parseBase(base, b.cfg.maxTargetBytes)
		if err != nil {
			if errors.Is(err, ErrTargetTooLong) {
				return Hop{}, err
			}
			return Hop{}, ErrBadBase
		}
		b.rememberBaseLocked(base, record)
	}

	if len(ref) > b.cfg.maxTargetBytes {
		return Hop{}, ErrTargetTooLong
	}
	h, err := resolveTarget(record, ref)
	if err != nil {
		return Hop{}, err
	}
	h.Generation = b.state.generation
	return h, nil
}

// Check decides whether a hop stays inside the allow list.
func (b *Binder) Check(h Hop, allow Set) (Verdict, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	state := b.state
	if allow.Version != state.version {
		return Verdict{}, ErrStaleSet
	}

	verdict := Verdict{Version: state.version, Reason: "host not allowed"}
	scheme := strings.ToLower(strings.TrimSpace(h.Scheme))
	if scheme != "http" && scheme != "https" {
		return verdict, ErrUnsafeScheme
	}

	host, err := normalizeHost(h.Host)
	if err != nil {
		return verdict, nil
	}
	hopPath := normalizePath(h.Path)
	for _, entry := range state.entries {
		entryScheme := strings.ToLower(strings.TrimSpace(entry.Scheme))
		if entryScheme != "" && entryScheme != scheme {
			continue
		}
		pattern, ok := normalizePattern(entry.Host)
		if !ok || !hostMatch(host, pattern) {
			continue
		}
		if entry.Prefix != "" && !strings.HasPrefix(hopPath, entry.Prefix) {
			verdict.Reason = "path outside allowed prefix"
			continue
		}
		verdict.Allowed = true
		verdict.Reason = "matched allow entry"
		break
	}
	return verdict, nil
}

// Location renders the hop as a Location header value.
func (b *Binder) Location(h Hop) (string, error) {
	host, err := normalizeHost(h.Host)
	if err != nil {
		return "", ErrInvalidHop
	}
	if h.Port < 0 || h.Port > 65535 {
		return "", ErrInvalidHop
	}

	scheme := strings.ToLower(strings.TrimSpace(h.Scheme))
	if scheme != "" && !validScheme(scheme) {
		return "", ErrInvalidHop
	}
	port := h.Port
	if defaultPort(scheme) == port {
		port = 0
	}

	hopPath := normalizePath(h.Path)
	u := &url.URL{
		Scheme:   scheme,
		Host:     renderHost(host, port),
		Path:     hopPath,
		RawQuery: strings.TrimPrefix(h.Query, "?"),
	}
	return u.String(), nil
}

// Follow advances the chain by n hops and stops at the configured limit.
func (b *Binder) Follow(h Hop, n int) (Hop, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if n <= 0 {
		return h, ErrBadHopCount
	}
	out := h
	if out.Depth < 0 {
		return h, ErrBadHopCount
	}
	if out.Depth > b.cfg.maxHops {
		out.Depth = b.cfg.maxHops
	}

	stepped := 0
	for stepped < n && out.Depth < b.cfg.maxHops {
		out.Depth++
		b.chain = append(b.chain, out)
		stepped++
	}
	if stepped < n {
		return out, ErrTooManyHops
	}
	return out, nil
}

// Load swaps the active allow list in one step.
func (b *Binder) Load(allow Set) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if allow.Version <= b.state.version {
		return ErrStaleSet
	}
	if len(allow.Entries) > b.cfg.maxEntries {
		return ErrSetFull
	}
	if err := validateEntries(allow.Entries); err != nil {
		return err
	}

	b.state = &binderState{
		version:    allow.Version,
		generation: b.state.generation + 1,
		entries:    cloneEntries(allow.Entries),
	}
	return nil
}

// Snapshot copies the redirect chain state.
func (b *Binder) Snapshot() (ChainState, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	return ChainState{
		Generation: b.state.generation,
		Resolved:   b.resolved,
		Hops:       cloneHops(b.chain),
		Version:    b.state.version,
		Entries:    cloneEntries(b.state.entries),
	}, nil
}

// Restore replaces the chain state with a previous snapshot.
func (b *Binder) Restore(st ChainState) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if st.Generation > b.state.generation {
		return ErrStaleState
	}
	if len(st.Entries) > b.cfg.maxEntries {
		return ErrSetFull
	}
	if err := validateEntries(st.Entries); err != nil {
		return err
	}
	for _, h := range st.Hops {
		if h.Depth < 0 || h.Depth > b.cfg.maxHops {
			return ErrTooManyHops
		}
	}

	entries := cloneEntries(st.Entries)
	hops := cloneHops(st.Hops)
	b.state = &binderState{
		version:    st.Version,
		generation: st.Generation,
		entries:    entries,
	}
	b.resolved = st.Resolved
	b.chain = hops
	b.clearBaseCacheLocked()
	return nil
}

// Version reports the active allow list version.
func (b *Binder) Version() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.state.version
}

func (b *Binder) baseLocked(key string) (baseRecord, bool) {
	element, ok := b.baseCache[key]
	if !ok {
		return baseRecord{}, false
	}
	b.cacheOrder.MoveToFront(element)
	return element.Value.(*cacheItem).record, true
}

func (b *Binder) rememberBaseLocked(key string, record baseRecord) {
	b.resolved++
	if b.cfg.cacheSize == 0 {
		return
	}

	if element, ok := b.baseCache[key]; ok {
		element.Value.(*cacheItem).record = record
		b.cacheOrder.MoveToFront(element)
		b.cacheEpoch++
		return
	}
	for b.cacheOrder.Len() >= b.cfg.cacheSize {
		oldest := b.cacheOrder.Back()
		if oldest == nil {
			break
		}
		item := oldest.Value.(*cacheItem)
		delete(b.baseCache, item.key)
		b.cacheOrder.Remove(oldest)
		b.cacheEpoch++
	}
	item := &cacheItem{key: key, record: record}
	b.baseCache[key] = b.cacheOrder.PushFront(item)
	b.cacheEpoch++
}

func (b *Binder) clearBaseCacheLocked() {
	if len(b.baseCache) == 0 {
		return
	}
	b.baseCache = make(map[string]*list.Element)
	b.cacheOrder.Init()
	b.cacheEpoch++
}

func parseBase(raw string, maxBytes int) (baseRecord, error) {
	h, err := parseTarget(raw, maxBytes)
	if err != nil {
		return baseRecord{}, err
	}
	if h.Scheme == "" || h.Host == "" {
		return baseRecord{}, ErrBadBase
	}
	return baseRecord{hop: h, url: urlFromHop(h)}, nil
}

func parseTarget(raw string, maxBytes int) (Hop, error) {
	if raw == "" {
		return Hop{}, ErrEmptyTarget
	}
	if len(raw) > maxBytes {
		return Hop{}, ErrTargetTooLong
	}

	normalized := normalizeSlashes(raw)
	u, err := url.Parse(normalized)
	if err != nil {
		return Hop{}, ErrBadTarget
	}
	if u.Scheme == "" {
		if u.Host == "" || !strings.HasPrefix(normalized, "//") {
			return Hop{}, ErrBadTarget
		}
	} else if u.Host == "" {
		return Hop{}, ErrBadTarget
	}

	h, err := hopFromURL(u, raw)
	if err != nil {
		return Hop{}, ErrBadTarget
	}
	return h, nil
}

func resolveTarget(base baseRecord, ref string) (Hop, error) {
	normalized := normalizeSlashes(ref)
	refURL, err := url.Parse(normalized)
	if err != nil {
		return Hop{}, ErrBadTarget
	}

	var u *url.URL
	switch {
	case refURL.Scheme != "":
		if refURL.Host == "" {
			return Hop{}, ErrBadTarget
		}
		u = refURL
	case refURL.Host != "":
		refURL.Scheme = base.hop.Scheme
		u = refURL
	default:
		u = base.url.ResolveReference(refURL)
	}

	h, err := hopFromURL(u, ref)
	if err != nil {
		return Hop{}, ErrBadTarget
	}
	return h, nil
}

func hopFromURL(u *url.URL, raw string) (Hop, error) {
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "" && !validScheme(scheme) {
		return Hop{}, ErrBadTarget
	}
	if u.Host == "" || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
		return Hop{}, ErrBadTarget
	}

	host, err := normalizeHost(u.Hostname())
	if err != nil {
		return Hop{}, ErrBadTarget
	}
	port := 0
	if rawPort := u.Port(); rawPort != "" {
		port, err = strconv.Atoi(rawPort)
		if err != nil || port < 1 || port > 65535 {
			return Hop{}, ErrBadTarget
		}
	}

	userInfo := ""
	if u.User != nil {
		userInfo = u.User.String()
	}
	return Hop{
		Scheme:   scheme,
		Host:     host,
		Port:     port,
		Path:     normalizePath(u.Path),
		Query:    u.RawQuery,
		UserInfo: userInfo,
		Raw:      raw,
	}, nil
}

func normalizeSlashes(raw string) string {
	value := strings.ReplaceAll(raw, "\\", "/")

	colon := strings.IndexByte(value, ':')
	delimiter := strings.IndexAny(value, "/?#")
	if colon > 0 && (delimiter < 0 || colon < delimiter) && validScheme(value[:colon]) {
		rest := value[colon+1:]
		if strings.HasPrefix(rest, "//") {
			slashes := 0
			for slashes < len(rest) && rest[slashes] == '/' {
				slashes++
			}
			return value[:colon+1] + "//" + rest[slashes:]
		}
		return value
	}

	if strings.HasPrefix(value, "//") {
		slashes := 0
		for slashes < len(value) && value[slashes] == '/' {
			slashes++
		}
		return "//" + value[slashes:]
	}
	return value
}

func normalizeHost(raw string) (string, error) {
	if raw == "" {
		return "", ErrInvalidHop
	}
	if strings.HasPrefix(raw, "[") {
		if !strings.HasSuffix(raw, "]") {
			return "", ErrInvalidHop
		}
		literal := raw[1 : len(raw)-1]
		if net.ParseIP(literal) == nil {
			return "", ErrInvalidHop
		}
		return strings.ToLower(literal), nil
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return "", ErrInvalidHop
	}
	if strings.ContainsAny(raw, "/\\@?#[]%") {
		return "", ErrInvalidHop
	}

	host := strings.ToLower(strings.TrimSuffix(raw, "."))
	if host == "" {
		return "", ErrInvalidHop
	}
	if strings.Contains(host, ":") {
		if net.ParseIP(host) == nil {
			return "", ErrInvalidHop
		}
		return host, nil
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return "", ErrInvalidHop
		}
	}
	return host, nil
}

func normalizePattern(raw string) (string, bool) {
	pattern := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[2:]
		host, err := normalizeHost(suffix)
		if err != nil || strings.Contains(host, ":") {
			return "", false
		}
		return "*." + host, true
	}
	host, err := normalizeHost(pattern)
	if err != nil {
		return "", false
	}
	return host, true
}

func hostMatch(host, pattern string) bool {
	if !strings.HasPrefix(pattern, "*.") {
		return host == pattern
	}
	suffix := pattern[1:]
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	label := strings.TrimSuffix(host, suffix)
	return label != "" && !strings.Contains(label, ".")
}

func validateEntries(entries []AllowEntry) error {
	for _, entry := range entries {
		host := strings.TrimSpace(entry.Host)
		if host == "" || strings.ContainsAny(host, "/\\@?#") {
			return ErrInvalidEntry
		}
		if strings.HasPrefix(host, "*.") {
			suffix := host[2:]
			if suffix == "" || strings.ContainsAny(suffix, "*:") {
				return ErrInvalidEntry
			}
			if _, err := normalizeHost(suffix); err != nil {
				return ErrInvalidEntry
			}
		} else {
			if strings.Contains(host, "*") {
				return ErrInvalidEntry
			}
			if _, err := normalizeHost(host); err != nil {
				return ErrInvalidEntry
			}
		}
		scheme := strings.TrimSpace(entry.Scheme)
		if scheme != "" && !validScheme(scheme) {
			return ErrInvalidEntry
		}
		if entry.Prefix != "" && !strings.HasPrefix(entry.Prefix, "/") {
			return ErrInvalidEntry
		}
	}
	return nil
}

func normalizePath(raw string) string {
	if raw == "" {
		return "/"
	}

	value := raw
	for i := 0; i < 4; i++ {
		decoded, err := url.PathUnescape(value)
		if err != nil || decoded == value {
			break
		}
		value = decoded
	}
	value = strings.ReplaceAll(value, "\\", "/")
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}

	trailingSlash := strings.HasSuffix(value, "/") || strings.HasSuffix(value, "/.")
	cleaned := path.Clean(value)
	if cleaned == "." {
		cleaned = "/"
	}
	if trailingSlash && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned
}

func validScheme(scheme string) bool {
	if scheme == "" {
		return false
	}
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case i > 0 && c >= '0' && c <= '9':
		case i > 0 && (c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

func defaultPort(scheme string) int {
	switch strings.ToLower(scheme) {
	case "http":
		return 80
	case "https":
		return 443
	default:
		return 0
	}
}

func renderHost(host string, port int) string {
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if port != 0 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func urlFromHop(h Hop) *url.URL {
	u := &url.URL{
		Scheme:   h.Scheme,
		Host:     renderHost(h.Host, h.Port),
		Path:     normalizePath(h.Path),
		RawQuery: h.Query,
	}
	if h.UserInfo != "" {
		if parsed, err := url.Parse("http://" + h.UserInfo + "@example.invalid/"); err == nil {
			u.User = parsed.User
		}
	}
	return u
}

func cloneEntries(entries []AllowEntry) []AllowEntry {
	if entries == nil {
		return nil
	}
	cloned := make([]AllowEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func cloneHops(hops []Hop) []Hop {
	if hops == nil {
		return nil
	}
	cloned := make([]Hop, len(hops))
	copy(cloned, hops)
	return cloned
}

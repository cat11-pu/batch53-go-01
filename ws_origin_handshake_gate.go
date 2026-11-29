// Package task gates WebSocket upgrades on Origin and subprotocol checks and
// keeps a single accepted handshake per connection.
package task

import (
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Errors returned by the handshake gate.
var (
	ErrNotUpgrade      = errors.New("not a websocket upgrade request")
	ErrNoKey           = errors.New("sec-websocket-key is missing")
	ErrBadKey          = errors.New("sec-websocket-key is malformed")
	ErrProtoTooLong    = errors.New("subprotocol exceeds length limit")
	ErrNoProto         = errors.New("client offered no subprotocol")
	ErrProtoMismatch   = errors.New("no common subprotocol")
	ErrAlreadyAccepted = errors.New("connection already upgraded")
	ErrTooManyConns    = errors.New("concurrent upgrade limit reached")
	ErrBadConnID       = errors.New("connection id is empty")
	ErrBadState        = errors.New("connection state is invalid")
)

// Reason bits reported by CheckOrigin and Audit.
const (
	// ReasonNoOrigin marks a missing Origin header.
	ReasonNoOrigin = 1 << iota
	// ReasonOriginDenied marks an Origin outside the allow set.
	ReasonOriginDenied
	// ReasonNoKey marks a missing Sec-WebSocket-Key.
	ReasonNoKey
	// ReasonBadKey marks a malformed Sec-WebSocket-Key.
	ReasonBadKey
	// ReasonProtoTooLong marks an over long subprotocol token.
	ReasonProtoTooLong
	// ReasonBadConn marks a missing connection id.
	ReasonBadConn
)

// Defaults used when no option overrides them.
const (
	// DefaultMaxProtoLen caps one subprotocol token.
	DefaultMaxProtoLen = 64
	// DefaultMaxConns caps concurrent upgrades.
	DefaultMaxConns = 8
	// wsGUID is the RFC 6455 accept key suffix.
	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

// Set is one allow list of origins.
type Set []string

// Handshake carries the parsed upgrade request of one connection.
type Handshake struct {
	Origin string
	Host   string
	Key    string
	Protos []string
	ConnID string
	// multiOrigin records that the request carried more than one Origin field.
	multiOrigin bool
}

// Verdict is the outcome of one origin or structure check.
type Verdict struct {
	OK     bool
	Reason int
	Detail string
}

// ConnState is the full replaceable state of accepted connections.
type ConnState struct {
	Accepted    []string
	MaxProtoLen int
	MaxConns    int
}

// Option configures process-wide defaults.
type Option func(*options)

// options carries the process-wide defaults.
type options struct {
	maxProtoLen int
	maxConns    int
}

// stateMu guards every piece of process-wide handshake state so that
// concurrent upgrades, accepted-connection records and snapshots are all
// observed atomically.
var (
	stateMu     sync.RWMutex
	accepted    = map[string]struct{}{}
	maxProtoLen = DefaultMaxProtoLen
	maxConns    = DefaultMaxConns
)

// headerHasToken reports whether name carries a comma-separated token equal
// to want, compared case-insensitively.
func headerHasToken(h http.Header, name, want string) bool {
	for _, value := range h.Values(name) {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), want) {
				return true
			}
		}
	}
	return false
}

// validKey reports whether key is standard base64 decoding to 16 bytes.
func validKey(key string) bool {
	raw, err := base64.StdEncoding.DecodeString(key)
	return err == nil && len(raw) == 16
}

// currentMaxProtoLen reads the configured subprotocol length limit.
func currentMaxProtoLen() int {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return maxProtoLen
}

// Parse reads the upgrade headers into one handshake value.
func Parse(h http.Header) (Handshake, error) {
	if !headerHasToken(h, "Upgrade", "websocket") ||
		!headerHasToken(h, "Connection", "upgrade") {
		return Handshake{}, ErrNotUpgrade
	}

	key := h.Get("Sec-WebSocket-Key")
	if key == "" {
		return Handshake{}, ErrNoKey
	}
	if !validKey(key) {
		return Handshake{}, ErrBadKey
	}

	var protos []string
	for _, value := range h.Values("Sec-WebSocket-Protocol") {
		for _, part := range strings.Split(value, ",") {
			if proto := strings.TrimSpace(part); proto != "" {
				protos = append(protos, proto)
			}
		}
	}

	limit := currentMaxProtoLen()
	for _, proto := range protos {
		if len(proto) > limit {
			return Handshake{}, ErrProtoTooLong
		}
	}

	hs := Handshake{
		Origin: h.Get("Origin"),
		Host:   h.Get("Host"),
		Key:    key,
		Protos: protos,
	}
	if len(h.Values("Origin")) > 1 {
		hs.multiOrigin = true
	}
	return hs, nil
}

// CheckOrigin decides whether the Origin of a handshake is allowed.
func CheckOrigin(h Handshake, allow Set) (Verdict, error) {
	// "null" and duplicated Origin fields are outright denials and must never
	// fall through to the missing-origin branch.
	if h.Origin == "null" || h.multiOrigin {
		return Verdict{OK: false, Reason: ReasonOriginDenied,
			Detail: "origin is null or duplicated"}, nil
	}
	if h.Origin == "" {
		return Verdict{OK: false, Reason: ReasonNoOrigin,
			Detail: "origin header is missing"}, nil
	}

	origin, err := url.Parse(h.Origin)
	if err != nil {
		return Verdict{OK: false, Reason: ReasonOriginDenied,
			Detail: "origin is malformed"}, nil
	}
	scheme, host, port, ok := originTuple(origin)
	if !ok {
		return Verdict{OK: false, Reason: ReasonOriginDenied,
			Detail: "origin is not an absolute origin"}, nil
	}

	for _, entry := range allow {
		allowed, err := url.Parse(entry)
		if err != nil {
			continue
		}
		allowScheme, allowHost, allowPort, allowOK := originTuple(allowed)
		if !allowOK {
			continue
		}
		if scheme == allowScheme && host == allowHost && port == allowPort {
			return Verdict{OK: true, Detail: "origin matched allow list"}, nil
		}
	}
	return Verdict{OK: false, Reason: ReasonOriginDenied,
		Detail: "origin is not on the allow list"}, nil
}

// originTuple reduces an origin URL to the comparable scheme/host/port triple.
// It rejects anything that carries a path, query, fragment or user info so an
// allow entry can never be matched by a suffixed variant. Default ports are
// normalised away: https/443 and http/80.
func originTuple(u *url.URL) (scheme, host, port string, ok bool) {
	if u.Scheme == "" || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", "", "", false
	}
	host = strings.ToLower(u.Hostname())
	port = u.Port()
	switch u.Scheme {
	case "https":
		if port == "443" {
			port = ""
		}
	case "http":
		if port == "80" {
			port = ""
		}
	}
	return u.Scheme, host, port, true
}

// NegotiateProto picks one subprotocol shared by client and server.
func NegotiateProto(h Handshake, sups []string) (string, error) {
	if len(h.Protos) == 0 {
		return "", ErrNoProto
	}
	supported := make(map[string]struct{}, len(sups))
	for _, proto := range sups {
		supported[proto] = struct{}{}
	}
	for _, proto := range h.Protos {
		if _, ok := supported[proto]; ok {
			return proto, nil
		}
	}
	return "", ErrProtoMismatch
}

// Accept writes the upgrade response headers for one connection.
func Accept(h Handshake) (http.Header, error) {
	if h.ConnID == "" {
		return nil, ErrBadConnID
	}

	stateMu.Lock()
	if _, seen := accepted[h.ConnID]; seen {
		stateMu.Unlock()
		return nil, ErrAlreadyAccepted
	}
	if len(accepted) >= maxConns {
		stateMu.Unlock()
		return nil, ErrTooManyConns
	}
	accepted[h.ConnID] = struct{}{}
	stateMu.Unlock()

	digest := sha1.Sum([]byte(h.Key + wsGUID))
	header := http.Header{}
	header.Set("Sec-WebSocket-Accept", base64.StdEncoding.EncodeToString(digest[:]))
	header.Set("Upgrade", "websocket")
	header.Set("Connection", "Upgrade")
	return header, nil
}

// Audit reports structural problems of one handshake as reason bits.
func Audit(h Handshake) (Verdict, error) {
	reason := 0
	switch {
	case h.Key == "":
		reason |= ReasonNoKey
	case !validKey(h.Key):
		reason |= ReasonBadKey
	}

	limit := currentMaxProtoLen()
	for _, proto := range h.Protos {
		if len(proto) > limit {
			reason |= ReasonProtoTooLong
			break
		}
	}

	if h.ConnID == "" {
		reason |= ReasonBadConn
	}
	return Verdict{OK: reason == 0, Reason: reason}, nil
}

// Snapshot serialises the accepted connections and the default limits.
func Snapshot() (ConnState, error) {
	stateMu.RLock()
	defer stateMu.RUnlock()

	ids := make([]string, 0, len(accepted))
	for id := range accepted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ConnState{
		Accepted:    ids,
		MaxProtoLen: maxProtoLen,
		MaxConns:    maxConns,
	}, nil
}

// Restore replaces the accepted connections and limits, all or nothing.
func Restore(st ConnState) error {
	if st.MaxProtoLen < 0 || st.MaxConns < 0 {
		return ErrBadState
	}
	next := make(map[string]struct{}, len(st.Accepted))
	for _, id := range st.Accepted {
		if id == "" {
			return ErrBadState
		}
		if _, dup := next[id]; dup {
			return ErrBadState
		}
		next[id] = struct{}{}
	}

	stateMu.Lock()
	accepted = next
	maxProtoLen = st.MaxProtoLen
	maxConns = st.MaxConns
	stateMu.Unlock()
	return nil
}

// WithMaxProtoLen sets the maximum length of one subprotocol token.
func WithMaxProtoLen(n int) Option {
	return func(o *options) { o.maxProtoLen = n }
}

// WithMaxConns sets the concurrent upgrade limit.
func WithMaxConns(n int) Option {
	return func(o *options) { o.maxConns = n }
}

// Configure applies defaults and clears the accepted connections.
func Configure(opts ...Option) error {
	cfg := options{maxProtoLen: DefaultMaxProtoLen, maxConns: DefaultMaxConns}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.maxProtoLen < 0 || cfg.maxConns < 0 {
		return ErrBadState
	}

	stateMu.Lock()
	maxProtoLen = cfg.maxProtoLen
	maxConns = cfg.maxConns
	accepted = map[string]struct{}{}
	stateMu.Unlock()
	return nil
}

// Reset clears the accepted connections and restores the default limits.
func Reset() {
	stateMu.Lock()
	accepted = map[string]struct{}{}
	maxProtoLen = DefaultMaxProtoLen
	maxConns = DefaultMaxConns
	stateMu.Unlock()
}

// Live reports how many connections have been accepted.
func Live() int {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return len(accepted)
}

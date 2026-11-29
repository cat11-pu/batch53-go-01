// Package task gates WebSocket upgrades on Origin and subprotocol checks and
// keeps a single accepted handshake per connection.
package task

import (
	"errors"
	"net/http"
)

// errNotImplemented marks behaviour that still has to be written.
var errNotImplemented = errors.New("not implemented")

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

// Parse reads the upgrade headers into one handshake value.
func Parse(h http.Header) (Handshake, error) { return Handshake{}, errNotImplemented }

// CheckOrigin decides whether the Origin of a handshake is allowed.
func CheckOrigin(h Handshake, allow Set) (Verdict, error) { return Verdict{}, errNotImplemented }

// NegotiateProto picks one subprotocol shared by client and server.
func NegotiateProto(h Handshake, sups []string) (string, error) { return "", errNotImplemented }

// Accept writes the upgrade response headers for one connection.
func Accept(h Handshake) (http.Header, error) { return nil, errNotImplemented }

// Audit reports structural problems of one handshake as reason bits.
func Audit(h Handshake) (Verdict, error) { return Verdict{}, errNotImplemented }

// Snapshot serialises the accepted connections and the default limits.
func Snapshot() (ConnState, error) { return ConnState{}, errNotImplemented }

// Restore replaces the accepted connections and limits, all or nothing.
func Restore(st ConnState) error { return errNotImplemented }

// WithMaxProtoLen sets the maximum length of one subprotocol token.
func WithMaxProtoLen(n int) Option { return func(o *options) {} }

// WithMaxConns sets the concurrent upgrade limit.
func WithMaxConns(n int) Option { return func(o *options) {} }

// Configure applies defaults and clears the accepted connections.
func Configure(opts ...Option) error { return errNotImplemented }

// Reset clears the accepted connections and restores the default limits.
func Reset() {}

// Live reports how many connections have been accepted.
func Live() int { return 0 }

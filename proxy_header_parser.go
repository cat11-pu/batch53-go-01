package task

import (
	"errors"
	"net/netip"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrIncomplete    = errors.New("header incomplete")
	ErrHeaderTooLong = errors.New("header exceeds limit")
	ErrProtocol      = errors.New("protocol violation")
	ErrAlreadyDone   = errors.New("header already parsed")
	ErrStateInvalid  = errors.New("state invalid")
)

// PROXY protocol version 2 command bytes.
const (
	CommandLocal byte = 0x20
	CommandProxy byte = 0x21
)

// Address families and transport protocols.
const (
	FamilyUnspec   byte = 0x0
	FamilyINet     byte = 0x1
	FamilyINet6    byte = 0x2
	ProtocolUnspec byte = 0x0
	ProtocolStream byte = 0x1
	ProtocolDgram  byte = 0x2
)

// ParseLimits bounds a single header.
type ParseLimits struct {
	MaxHeaderBytes int
	MaxTLVs        int
}

// ProxyHeader is one decoded PROXY protocol header.
type ProxyHeader struct {
	Version  int
	Command  byte
	Family   byte
	Protocol byte
	Src      netip.AddrPort
	Dst      netip.AddrPort
	TLVs     map[byte][]byte
	RawLen   int
}

// ParserState is the portable form of a partially consumed header.
type ParserState struct {
	Pending   []byte
	Consumed  int
	Done      bool
	Header    ProxyHeader
	HasHeader bool
}

// Parser consumes a PROXY protocol header from a byte stream.
type Parser struct {
	limits ParseLimits
}

// NewParser creates a parser with the given limits.
func NewParser(limits ParseLimits) *Parser {
	return &Parser{limits: limits}
}

// Feed appends bytes and reports the header once it is complete.
func (p *Parser) Feed(b []byte) (ProxyHeader, error) { return ProxyHeader{}, errNotImplemented }

// Need reports how many more bytes are required, or -1 when unknown.
func (p *Parser) Need() int { return 0 }

// Local reports whether the parsed header carried the LOCAL command.
func (p *Parser) Local() bool { return false }

// TLV returns a decoded TLV value by type.
func (p *Parser) TLV(kind byte) ([]byte, bool) { return nil, false }

// Reset clears the parser so a new header can be consumed.
func (p *Parser) Reset() error { return errNotImplemented }

// Snapshot captures the unparsed remainder and counters.
func (p *Parser) Snapshot() (ParserState, error) { return ParserState{}, errNotImplemented }

// Restore reinstates a snapshot.
func (p *Parser) Restore(s ParserState) error { return errNotImplemented }

// Consumed reports how many stream bytes belonged to the header.
func (p *Parser) Consumed() int { return 0 }

// Buffered reports how many bytes are held waiting for more input.
func (p *Parser) Buffered() int { return 0 }

// Done reports whether a header has been fully parsed.
func (p *Parser) Done() bool { return false }

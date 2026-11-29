package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

var (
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

const (
	v1Prefix       = "PROXY "
	v2SignatureLen = 12
	v2PreambleLen  = 16
	v4AddressLen   = 12
	v6AddressLen   = 36
)

var v2Signature = []byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A}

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
	limits    ParseLimits
	pending   []byte
	consumed  int
	done      bool
	header    ProxyHeader
	hasHeader bool
}

// NewParser creates a parser with the given limits.
func NewParser(limits ParseLimits) *Parser {
	return &Parser{limits: limits}
}

// Feed appends bytes and reports the header once it is complete.
func (p *Parser) Feed(b []byte) (ProxyHeader, error) {
	if p.done {
		return ProxyHeader{}, ErrAlreadyDone
	}
	if len(b) != 0 {
		p.pending = append(p.pending, b...)
	}
	return p.parse()
}

func (p *Parser) parse() (ProxyHeader, error) {
	if len(p.pending) == 0 {
		return ProxyHeader{}, ErrIncomplete
	}

	switch p.pending[0] {
	case 'P':
		return p.parseV1()
	case '\r':
		return p.parseV2()
	default:
		if p.limits.MaxHeaderBytes >= 0 && len(p.pending) > p.limits.MaxHeaderBytes {
			return p.fail(ErrHeaderTooLong)
		}
		return p.fail(ErrProtocol)
	}
}

func (p *Parser) parseV1() (ProxyHeader, error) {
	lineEnd := bytes.IndexByte(p.pending, '\n')
	if lineEnd < 0 {
		if p.limits.MaxHeaderBytes >= 0 && len(p.pending) > p.limits.MaxHeaderBytes {
			return p.fail(ErrHeaderTooLong)
		}
		if len(p.pending) < len(v1Prefix) {
			if bytes.HasPrefix([]byte(v1Prefix), p.pending) {
				return p.incomplete()
			}
			return p.fail(ErrProtocol)
		}
		if !bytes.HasPrefix(p.pending, []byte(v1Prefix)) {
			return p.fail(ErrProtocol)
		}
		return p.incomplete()
	}

	rawLen := lineEnd + 1
	if p.limits.MaxHeaderBytes >= 0 && rawLen > p.limits.MaxHeaderBytes {
		return p.fail(ErrHeaderTooLong)
	}
	if lineEnd == 0 || p.pending[lineEnd-1] != '\r' {
		return p.fail(ErrProtocol)
	}

	line := p.pending[:lineEnd-1]
	if bytes.IndexByte(line, '\r') >= 0 {
		return p.fail(ErrProtocol)
	}
	if !bytes.HasPrefix(line, []byte(v1Prefix)) {
		return p.fail(ErrProtocol)
	}

	h, err := decodeV1(line[len(v1Prefix):])
	if err != nil {
		return p.fail(err)
	}
	h.RawLen = rawLen
	if h.TLVs == nil {
		h.TLVs = make(map[byte][]byte)
	}

	p.pending = append([]byte(nil), p.pending[rawLen:]...)
	p.consumed += rawLen
	p.done = true
	p.header = cloneHeader(h)
	p.hasHeader = true
	return cloneHeader(h), nil
}

func decodeV1(rest []byte) (ProxyHeader, error) {
	fields := strings.Fields(string(rest))
	if len(fields) < 1 {
		return ProxyHeader{}, ErrProtocol
	}

	h := ProxyHeader{
		Version: 1,
		Command: CommandProxy,
		TLVs:    make(map[byte][]byte),
	}
	switch fields[0] {
	case "UNKNOWN":
		h.Family = FamilyUnspec
		h.Protocol = ProtocolUnspec
		return h, nil
	case "TCP4":
		if len(fields) != 5 {
			return ProxyHeader{}, ErrProtocol
		}
		src, srcPort, ok := parseV1Endpoint(fields[1], fields[3], true)
		if !ok {
			return ProxyHeader{}, ErrProtocol
		}
		dst, dstPort, ok := parseV1Endpoint(fields[2], fields[4], true)
		if !ok {
			return ProxyHeader{}, ErrProtocol
		}
		h.Family = FamilyINet
		h.Protocol = ProtocolStream
		h.Src = netip.AddrPortFrom(src, srcPort)
		h.Dst = netip.AddrPortFrom(dst, dstPort)
		return h, nil
	case "TCP6":
		if len(fields) != 5 {
			return ProxyHeader{}, ErrProtocol
		}
		src, srcPort, ok := parseV1Endpoint(fields[1], fields[3], false)
		if !ok {
			return ProxyHeader{}, ErrProtocol
		}
		dst, dstPort, ok := parseV1Endpoint(fields[2], fields[4], false)
		if !ok {
			return ProxyHeader{}, ErrProtocol
		}
		h.Family = FamilyINet6
		h.Protocol = ProtocolStream
		h.Src = netip.AddrPortFrom(src, srcPort)
		h.Dst = netip.AddrPortFrom(dst, dstPort)
		return h, nil
	default:
		return ProxyHeader{}, ErrProtocol
	}
}

func parseV1Endpoint(rawAddr, rawPort string, ipv4 bool) (netip.Addr, uint16, bool) {
	addr, err := netip.ParseAddr(rawAddr)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, 0, false
	}
	if ipv4 {
		if !addr.Is4() {
			return netip.Addr{}, 0, false
		}
	} else if !addr.Is6() {
		return netip.Addr{}, 0, false
	}

	if rawPort == "" {
		return netip.Addr{}, 0, false
	}
	for i := 0; i < len(rawPort); i++ {
		if rawPort[i] < '0' || rawPort[i] > '9' {
			return netip.Addr{}, 0, false
		}
	}
	port, err := strconv.ParseUint(rawPort, 10, 16)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	return addr, uint16(port), true
}

func (p *Parser) parseV2() (ProxyHeader, error) {
	n := len(p.pending)

	sigLen := n
	if sigLen > v2SignatureLen {
		sigLen = v2SignatureLen
	}
	if !bytes.Equal(p.pending[:sigLen], v2Signature[:sigLen]) {
		return p.fail(ErrProtocol)
	}
	if n < v2PreambleLen {
		if p.limits.MaxHeaderBytes >= 0 && n > p.limits.MaxHeaderBytes {
			return p.fail(ErrHeaderTooLong)
		}
		return p.incomplete()
	}

	command := p.pending[12]
	if command != CommandLocal && command != CommandProxy {
		return p.fail(ErrProtocol)
	}

	family := p.pending[13] >> 4
	protocol := p.pending[13] & 0x0f
	if !validV2FamilyProtocol(family, protocol) {
		return p.fail(ErrProtocol)
	}

	payloadLen := int(binary.BigEndian.Uint16(p.pending[14:16]))
	rawLen := v2PreambleLen + payloadLen
	if p.limits.MaxHeaderBytes >= 0 && rawLen > p.limits.MaxHeaderBytes {
		return p.fail(ErrHeaderTooLong)
	}
	if n < rawLen {
		return p.incomplete()
	}

	h, err := decodeV2(command, family, protocol, p.pending[v2PreambleLen:rawLen], p.limits.MaxTLVs)
	if err != nil {
		return p.fail(err)
	}
	h.RawLen = rawLen

	p.pending = append([]byte(nil), p.pending[rawLen:]...)
	p.consumed += rawLen
	p.done = true
	p.header = cloneHeader(h)
	p.hasHeader = true
	return cloneHeader(h), nil
}

func validV2FamilyProtocol(family, protocol byte) bool {
	switch family {
	case FamilyUnspec:
		return protocol == ProtocolUnspec
	case FamilyINet, FamilyINet6:
		return protocol == ProtocolStream || protocol == ProtocolDgram
	default:
		return false
	}
}

func decodeV2(command, family, protocol byte, payload []byte, maxTLVs int) (ProxyHeader, error) {
	h := ProxyHeader{
		Version:  2,
		Command:  command,
		Family:   family,
		Protocol: protocol,
		TLVs:     make(map[byte][]byte),
	}

	addressLen := 0
	switch family {
	case FamilyINet:
		addressLen = v4AddressLen
	case FamilyINet6:
		addressLen = v6AddressLen
	}
	if len(payload) < addressLen {
		return ProxyHeader{}, ErrProtocol
	}

	if command == CommandProxy {
		switch family {
		case FamilyINet:
			h.Src = netip.AddrPortFrom(
				netip.AddrFrom4([4]byte(payload[0:4])),
				binary.BigEndian.Uint16(payload[8:10]),
			)
			h.Dst = netip.AddrPortFrom(
				netip.AddrFrom4([4]byte(payload[4:8])),
				binary.BigEndian.Uint16(payload[10:12]),
			)
		case FamilyINet6:
			h.Src = netip.AddrPortFrom(
				netip.AddrFrom16([16]byte(payload[0:16])),
				binary.BigEndian.Uint16(payload[32:34]),
			)
			h.Dst = netip.AddrPortFrom(
				netip.AddrFrom16([16]byte(payload[16:32])),
				binary.BigEndian.Uint16(payload[34:36]),
			)
		}
	}

	tlvs, err := decodeTLVs(payload[addressLen:], maxTLVs)
	if err != nil {
		return ProxyHeader{}, err
	}
	h.TLVs = tlvs
	return h, nil
}

func decodeTLVs(b []byte, maxTLVs int) (map[byte][]byte, error) {
	tlvs := make(map[byte][]byte)
	count := 0
	for len(b) != 0 {
		if len(b) < 3 {
			return nil, ErrProtocol
		}
		kind := b[0]
		valueLen := int(binary.BigEndian.Uint16(b[1:3]))
		if len(b)-3 < valueLen {
			return nil, ErrProtocol
		}
		count++
		if maxTLVs >= 0 && count > maxTLVs {
			return nil, ErrProtocol
		}
		value := b[3 : 3+valueLen]
		if isKnownTLV(kind) {
			tlvs[kind] = append([]byte(nil), value...)
		}
		b = b[3+valueLen:]
	}
	return tlvs, nil
}

func isKnownTLV(kind byte) bool {
	switch kind {
	case 0x01, 0x02, 0x03, 0x04, 0x05, 0x20, 0x30:
		return true
	default:
		return false
	}
}

func (p *Parser) incomplete() (ProxyHeader, error) {
	return ProxyHeader{}, ErrIncomplete
}

func (p *Parser) fail(err error) (ProxyHeader, error) {
	p.consumed += len(p.pending)
	p.pending = nil
	p.done = false
	p.header = ProxyHeader{}
	p.hasHeader = false
	return ProxyHeader{}, err
}

// Need reports how many more bytes are required, or -1 when unknown.
func (p *Parser) Need() int {
	if p.done {
		return 0
	}
	if len(p.pending) == 0 || p.pending[0] != '\r' || len(p.pending) < v2PreambleLen {
		return -1
	}
	rawLen := v2PreambleLen + int(binary.BigEndian.Uint16(p.pending[14:16]))
	if rawLen <= len(p.pending) {
		return 0
	}
	return rawLen - len(p.pending)
}

// Local reports whether the parsed header carried the LOCAL command.
func (p *Parser) Local() bool {
	return p.done && p.hasHeader && p.header.Command == CommandLocal
}

// TLV returns a decoded TLV value by type.
func (p *Parser) TLV(kind byte) ([]byte, bool) {
	if !p.done || !p.hasHeader {
		return nil, false
	}
	value, ok := p.header.TLVs[kind]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), value...), true
}

// Reset clears the parser so a new header can be consumed.
func (p *Parser) Reset() error {
	p.pending = nil
	p.consumed = 0
	p.done = false
	p.header = ProxyHeader{}
	p.hasHeader = false
	return nil
}

// Snapshot captures the unparsed remainder and counters.
func (p *Parser) Snapshot() (ParserState, error) {
	return ParserState{
		Pending:   append([]byte(nil), p.pending...),
		Consumed:  p.Consumed(),
		Done:      p.done,
		Header:    cloneHeader(p.header),
		HasHeader: p.hasHeader,
	}, nil
}

// Restore reinstates a snapshot.
func (p *Parser) Restore(s ParserState) error {
	if !p.validState(s) {
		return ErrStateInvalid
	}

	consumed := s.Consumed
	if !s.Done {
		consumed -= len(s.Pending)
	}
	if consumed < 0 {
		return ErrStateInvalid
	}

	p.pending = append([]byte(nil), s.Pending...)
	p.consumed = consumed
	p.done = s.Done
	p.header = cloneHeader(s.Header)
	p.hasHeader = s.HasHeader
	return nil
}

func (p *Parser) validState(s ParserState) bool {
	if s.Consumed < 0 {
		return false
	}
	if s.Done {
		if !s.HasHeader || s.Header.RawLen <= 0 || s.Consumed < s.Header.RawLen {
			return false
		}
		if p.limits.MaxHeaderBytes >= 0 && s.Header.RawLen > p.limits.MaxHeaderBytes {
			return false
		}
		return validDecodedHeader(s.Header)
	}
	if s.HasHeader || s.Consumed < len(s.Pending) {
		return false
	}
	if len(s.Pending) == 0 {
		return true
	}
	if p.limits.MaxHeaderBytes >= 0 && len(s.Pending) > p.limits.MaxHeaderBytes {
		return false
	}
	return validPartialHeader(s.Pending)
}

func validDecodedHeader(h ProxyHeader) bool {
	switch h.Version {
	case 1:
		if h.Command != CommandProxy {
			return false
		}
		switch h.Family {
		case FamilyUnspec:
			return h.Protocol == ProtocolUnspec
		case FamilyINet, FamilyINet6:
			return h.Protocol == ProtocolStream
		default:
			return false
		}
	case 2:
		if h.Command != CommandLocal && h.Command != CommandProxy {
			return false
		}
		return validV2FamilyProtocol(h.Family, h.Protocol)
	default:
		return false
	}
}

func validPartialHeader(b []byte) bool {
	switch b[0] {
	case 'P':
		if len(b) < len(v1Prefix) {
			return bytes.HasPrefix([]byte(v1Prefix), b)
		}
		if !bytes.HasPrefix(b, []byte(v1Prefix)) {
			return false
		}
		return bytes.IndexByte(b, '\n') < 0
	case '\r':
		sigLen := len(b)
		if sigLen > v2SignatureLen {
			sigLen = v2SignatureLen
		}
		if !bytes.Equal(b[:sigLen], v2Signature[:sigLen]) {
			return false
		}
		if len(b) < v2PreambleLen {
			return true
		}
		command := b[12]
		if command != CommandLocal && command != CommandProxy {
			return false
		}
		family := b[13] >> 4
		protocol := b[13] & 0x0f
		if !validV2FamilyProtocol(family, protocol) {
			return false
		}
		rawLen := v2PreambleLen + int(binary.BigEndian.Uint16(b[14:16]))
		return len(b) < rawLen
	default:
		return false
	}
}

// Consumed reports how many stream bytes belonged to the header.
func (p *Parser) Consumed() int {
	if p.done {
		return p.consumed
	}
	return p.consumed + len(p.pending)
}

// Buffered reports how many bytes are held waiting for more input.
func (p *Parser) Buffered() int { return len(p.pending) }

// Done reports whether a header has been fully parsed.
func (p *Parser) Done() bool { return p.done }

func cloneHeader(h ProxyHeader) ProxyHeader {
	h.TLVs = cloneTLVs(h.TLVs)
	return h
}

func cloneTLVs(tlvs map[byte][]byte) map[byte][]byte {
	if tlvs == nil {
		return nil
	}
	out := make(map[byte][]byte, len(tlvs))
	for kind, value := range tlvs {
		out[kind] = append([]byte(nil), value...)
	}
	return out
}

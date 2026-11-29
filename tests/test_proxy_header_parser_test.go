package task

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"

	impl "gsb/batch53-go-safety-c-15"
)

func parseLimits() impl.ParseLimits {
	return impl.ParseLimits{MaxHeaderBytes: 512, MaxTLVs: 8}
}

func v2Preamble(command, family, protocol byte, payload []byte) []byte {
	b := make([]byte, 16, 16+len(payload))
	copy(b, []byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A})
	b[12] = 0x20 | command
	b[13] = family<<4 | protocol
	binary.BigEndian.PutUint16(b[14:16], uint16(len(payload)))
	return append(b, payload...)
}

func v4Addrs(src, dst string, sport, dport uint16) []byte {
	b := make([]byte, 12)
	sa := netip.MustParseAddr(src).As4()
	da := netip.MustParseAddr(dst).As4()
	copy(b[0:4], sa[:])
	copy(b[4:8], da[:])
	binary.BigEndian.PutUint16(b[8:10], sport)
	binary.BigEndian.PutUint16(b[10:12], dport)
	return b
}

func v6Addrs(src, dst string, sport, dport uint16) []byte {
	b := make([]byte, 36)
	sa := netip.MustParseAddr(src).As16()
	da := netip.MustParseAddr(dst).As16()
	copy(b[0:16], sa[:])
	copy(b[16:32], da[:])
	binary.BigEndian.PutUint16(b[32:34], sport)
	binary.BigEndian.PutUint16(b[34:36], dport)
	return b
}

func tlvBytes(kind byte, value string) []byte {
	b := make([]byte, 3+len(value))
	b[0] = kind
	binary.BigEndian.PutUint16(b[1:3], uint16(len(value)))
	copy(b[3:], value)
	return b
}

func TestFeedV1ParsesTCP4(t *testing.T) {
	p := impl.NewParser(parseLimits())
	line := []byte("PROXY TCP4 192.0.2.10 198.51.100.7 56324 443\r\n")
	h, err := p.Feed(line)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.Version != 1 || h.Command != impl.CommandProxy {
		t.Fatalf("version/command = %d/%#x", h.Version, h.Command)
	}
	if h.Family != impl.FamilyINet || h.Protocol != impl.ProtocolStream {
		t.Fatalf("family/protocol = %#x/%#x", h.Family, h.Protocol)
	}
	if h.Src.String() != "192.0.2.10:56324" {
		t.Fatalf("src = %s", h.Src)
	}
	if h.Dst.String() != "198.51.100.7:443" {
		t.Fatalf("dst = %s", h.Dst)
	}
	if h.RawLen != len(line) {
		t.Fatalf("raw length %d, want %d", h.RawLen, len(line))
	}
	if !p.Done() || p.Consumed() != len(line) || p.Buffered() != 0 {
		t.Fatalf("done=%v consumed=%d buffered=%d", p.Done(), p.Consumed(), p.Buffered())
	}
}

func TestFeedV1ParsesTCP6(t *testing.T) {
	p := impl.NewParser(parseLimits())
	line := []byte("PROXY TCP6 2001:db8::1 2001:db8::2 443 51000\r\n")
	h, err := p.Feed(line)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.Version != 1 {
		t.Fatalf("version = %d", h.Version)
	}
	if h.Family != impl.FamilyINet6 {
		t.Fatalf("family = %#x, want inet6", h.Family)
	}
	if h.Src.String() != "[2001:db8::1]:443" || h.Dst.String() != "[2001:db8::2]:51000" {
		t.Fatalf("src/dst = %s %s", h.Src, h.Dst)
	}
}

func TestFeedV1IncrementalChunks(t *testing.T) {
	p := impl.NewParser(parseLimits())
	line := []byte("PROXY TCP4 203.0.113.9 203.0.113.10 1234 80\r\n")
	first := line[:12]
	second := line[12:25]
	rest := line[25:]
	if _, err := p.Feed(first); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("first chunk: want ErrIncomplete, got %v", err)
	}
	if _, err := p.Feed(second); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("second chunk: want ErrIncomplete, got %v", err)
	}
	h, err := p.Feed(rest)
	if err != nil {
		t.Fatalf("final chunk: %v", err)
	}
	if h.Src.String() != "203.0.113.9:1234" {
		t.Fatalf("src = %s", h.Src)
	}
	if p.Consumed() != len(line) {
		t.Fatalf("consumed %d, want %d", p.Consumed(), len(line))
	}
	if p.Buffered() != 0 {
		t.Fatalf("buffered %d after completion", p.Buffered())
	}
}

func TestFeedV1NeedUnknownBeforeTerminator(t *testing.T) {
	p := impl.NewParser(parseLimits())
	if _, err := p.Feed([]byte("PROXY TCP4 192.0")); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("want ErrIncomplete, got %v", err)
	}
	if got := p.Need(); got != -1 {
		t.Fatalf("need = %d, want -1 while scanning for terminator", got)
	}
}

func TestFeedV1RejectsUnknownProtocol(t *testing.T) {
	p := impl.NewParser(parseLimits())
	if _, err := p.Feed([]byte("PROXY SCTP4 192.0.2.1 198.51.100.7 1 2\r\n")); !errors.Is(err, impl.ErrProtocol) {
		t.Fatalf("want ErrProtocol, got %v", err)
	}
	if p.Buffered() != 0 {
		t.Fatalf("parser kept %d bytes after protocol error", p.Buffered())
	}
}

func TestFeedV1TooLongRejected(t *testing.T) {
	p := impl.NewParser(impl.ParseLimits{MaxHeaderBytes: 32, MaxTLVs: 4})
	long := bytes.Repeat([]byte("A"), 48)
	if _, err := p.Feed(long); !errors.Is(err, impl.ErrHeaderTooLong) {
		t.Fatalf("want ErrHeaderTooLong, got %v", err)
	}
	if p.Buffered() != 0 {
		t.Fatalf("parser buffered %d bytes after overflow", p.Buffered())
	}
}

func TestFeedV2ParsesIPv4TCP(t *testing.T) {
	p := impl.NewParser(parseLimits())
	raw := v2Preamble(0x1, impl.FamilyINet, impl.ProtocolStream, v4Addrs("10.0.0.5", "10.0.0.9", 40000, 8443))
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.Version != 2 || h.Command != impl.CommandProxy {
		t.Fatalf("version/command = %d/%#x", h.Version, h.Command)
	}
	if h.Src.String() != "10.0.0.5:40000" || h.Dst.String() != "10.0.0.9:8443" {
		t.Fatalf("src/dst = %s %s", h.Src, h.Dst)
	}
	if h.RawLen != len(raw) {
		t.Fatalf("raw length %d, want %d", h.RawLen, len(raw))
	}
	if p.Local() {
		t.Fatal("PROXY command reported as local")
	}
}

func TestFeedV2ParsesIPv6UDP(t *testing.T) {
	p := impl.NewParser(parseLimits())
	raw := v2Preamble(0x1, impl.FamilyINet6, impl.ProtocolDgram, v6Addrs("2001:db8::5", "2001:db8::6", 5353, 5353))
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.Family != impl.FamilyINet6 || h.Protocol != impl.ProtocolDgram {
		t.Fatalf("family/protocol = %#x/%#x", h.Family, h.Protocol)
	}
	if h.Src.String() != "[2001:db8::5]:5353" {
		t.Fatalf("src = %s", h.Src)
	}
}

func TestFeedV2TLVKnownValue(t *testing.T) {
	p := impl.NewParser(parseLimits())
	payload := append(v4Addrs("10.1.1.1", "10.1.1.2", 1000, 2000), tlvBytes(0x02, "edge")...)
	raw := v2Preamble(0x1, impl.FamilyINet, impl.ProtocolStream, payload)
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.RawLen != len(raw) {
		t.Fatalf("raw length %d, want %d", h.RawLen, len(raw))
	}
	val, ok := p.TLV(0x02)
	if !ok || string(val) != "edge" {
		t.Fatalf("tlv 0x02 = %q ok=%v", val, ok)
	}
}

func TestFeedV2UnknownTLVSkippedButCounted(t *testing.T) {
	p := impl.NewParser(parseLimits())
	payload := append(v4Addrs("10.2.2.1", "10.2.2.2", 3000, 4000), tlvBytes(0xEE, "xyz")...)
	payload = append(payload, tlvBytes(0x02, "h2")...)
	raw := v2Preamble(0x1, impl.FamilyINet, impl.ProtocolStream, payload)
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if h.RawLen != len(raw) {
		t.Fatalf("raw length %d, want %d", h.RawLen, len(raw))
	}
	if _, ok := p.TLV(0xEE); ok {
		t.Fatal("unknown tlv surfaced as decoded")
	}
	if val, ok := p.TLV(0x02); !ok || string(val) != "h2" {
		t.Fatalf("known tlv after unknown = %q ok=%v", val, ok)
	}
}

func TestFeedV2LocalCommandClearsAddresses(t *testing.T) {
	p := impl.NewParser(parseLimits())
	raw := v2Preamble(0x0, impl.FamilyINet, impl.ProtocolStream, v4Addrs("10.3.3.1", "10.3.3.2", 5000, 6000))
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("feed: %v", err)
	}
	if !p.Local() {
		t.Fatal("LOCAL command not reported")
	}
	if h.Src.IsValid() || h.Dst.IsValid() {
		t.Fatalf("local header carries peer addresses: %s %s", h.Src, h.Dst)
	}
}

func TestFeedV2RejectsFamilyProtocolMismatch(t *testing.T) {
	p := impl.NewParser(parseLimits())
	raw := v2Preamble(0x1, impl.FamilyINet, impl.ProtocolUnspec, v4Addrs("10.4.4.1", "10.4.4.2", 7000, 8000))
	if _, err := p.Feed(raw); !errors.Is(err, impl.ErrProtocol) {
		t.Fatalf("want ErrProtocol, got %v", err)
	}
}

func TestFeedRejectsInputAfterDone(t *testing.T) {
	p := impl.NewParser(parseLimits())
	if _, err := p.Feed([]byte("PROXY TCP4 192.0.2.1 198.51.100.7 1 2\r\n")); err != nil {
		t.Fatalf("first feed: %v", err)
	}
	if _, err := p.Feed([]byte("PROXY TCP4 192.0.2.1 198.51.100.7 1 2\r\n")); !errors.Is(err, impl.ErrAlreadyDone) {
		t.Fatalf("want ErrAlreadyDone, got %v", err)
	}
}

func TestResetAllowsReparse(t *testing.T) {
	p := impl.NewParser(parseLimits())
	if _, err := p.Feed([]byte("PROXY TCP4 192.0.2.1 198.51.100.7 1 2\r\n")); err != nil {
		t.Fatalf("first feed: %v", err)
	}
	if err := p.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
	raw := v2Preamble(0x1, impl.FamilyINet, impl.ProtocolStream, v4Addrs("10.5.5.1", "10.5.5.2", 9000, 9100))
	h, err := p.Feed(raw)
	if err != nil {
		t.Fatalf("second feed: %v", err)
	}
	if h.Version != 2 {
		t.Fatalf("version after reset = %d, want 2", h.Version)
	}
	if _, ok := p.TLV(0x02); ok {
		t.Fatal("stale tlv survived reset")
	}
}

func TestSnapshotRestoreMidHeader(t *testing.T) {
	p := impl.NewParser(parseLimits())
	line := []byte("PROXY TCP4 198.18.0.1 198.18.0.2 1111 2222\r\n")
	if _, err := p.Feed(line[:20]); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("partial feed: %v", err)
	}
	state, err := p.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	moved := impl.NewParser(parseLimits())
	if err := moved.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	h, err := moved.Feed(line[20:])
	if err != nil {
		t.Fatalf("feed remainder: %v", err)
	}
	if h.Src.String() != "198.18.0.1:1111" || h.Dst.String() != "198.18.0.2:2222" {
		t.Fatalf("src/dst = %s %s", h.Src, h.Dst)
	}
	if moved.Consumed() != len(line) {
		t.Fatalf("consumed %d, want %d", moved.Consumed(), len(line))
	}
}

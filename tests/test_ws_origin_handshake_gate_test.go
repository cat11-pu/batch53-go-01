package task

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-19"
)

const sampleKey = "dGhlIHNhbXBsZSBub25jZQ=="

func upgradeHeader() http.Header {
	h := http.Header{}
	h.Set("Upgrade", "websocket")
	h.Set("Connection", "Upgrade")
	h.Set("Host", "api.example.com")
	h.Set("Sec-WebSocket-Key", sampleKey)
	return h
}

func TestParseRejectsPlainRequest(t *testing.T) {
	impl.Reset()
	if _, err := impl.Parse(http.Header{}); !errors.Is(err, impl.ErrNotUpgrade) {
		t.Fatalf("want ErrNotUpgrade, got %v", err)
	}
	h := upgradeHeader()
	h.Set("Connection", "keep-alive")
	if _, err := impl.Parse(h); !errors.Is(err, impl.ErrNotUpgrade) {
		t.Fatalf("want ErrNotUpgrade without upgrade token, got %v", err)
	}
}

func TestParseRejectsMissingKey(t *testing.T) {
	impl.Reset()
	h := upgradeHeader()
	h.Del("Sec-WebSocket-Key")
	if _, err := impl.Parse(h); !errors.Is(err, impl.ErrNoKey) {
		t.Fatalf("want ErrNoKey, got %v", err)
	}
}

func TestParseRejectsBadKey(t *testing.T) {
	impl.Reset()
	h := upgradeHeader()
	h.Set("Sec-WebSocket-Key", "not-base64")
	if _, err := impl.Parse(h); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("want ErrBadKey, got %v", err)
	}
	h.Set("Sec-WebSocket-Key", "YWJj")
	if _, err := impl.Parse(h); !errors.Is(err, impl.ErrBadKey) {
		t.Fatalf("want ErrBadKey for short key, got %v", err)
	}
}

func TestParseSplitsProtocols(t *testing.T) {
	impl.Reset()
	h := upgradeHeader()
	h.Set("Sec-WebSocket-Protocol", "chat, superchat")
	hs, err := impl.Parse(h)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if hs.Key != sampleKey || hs.Host != "api.example.com" {
		t.Fatalf("parsed wrong key or host: %+v", hs)
	}
	if len(hs.Protos) != 2 || hs.Protos[0] != "chat" || hs.Protos[1] != "superchat" {
		t.Fatalf("want [chat superchat], got %v", hs.Protos)
	}
}

func TestCheckOriginRejectsMissingOrigin(t *testing.T) {
	impl.Reset()
	v, err := impl.CheckOrigin(impl.Handshake{Host: "api.example.com"}, impl.Set{"https://app.example.com"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if v.OK || v.Reason&impl.ReasonNoOrigin == 0 {
		t.Fatalf("want ReasonNoOrigin rejection, got %+v", v)
	}
}

func TestCheckOriginRejectsSuffixTrick(t *testing.T) {
	impl.Reset()
	allow := impl.Set{"https://app.example.com"}
	for _, origin := range []string{
		"https://app.example.com.evil.test",
		"https://evil.test",
		"http://app.example.com",
	} {
		v, err := impl.CheckOrigin(impl.Handshake{Origin: origin}, allow)
		if err != nil {
			t.Fatalf("check %q: %v", origin, err)
		}
		if v.OK || v.Reason&impl.ReasonOriginDenied == 0 {
			t.Fatalf("origin %q must be denied, got %+v", origin, v)
		}
	}
}

func TestCheckOriginAcceptsExactHost(t *testing.T) {
	impl.Reset()
	v, err := impl.CheckOrigin(impl.Handshake{Origin: "https://app.example.com"}, impl.Set{"https://APP.example.com"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !v.OK || v.Reason != 0 {
		t.Fatalf("want accepted origin, got %+v", v)
	}
}

func TestNegotiateProtoPicksSingleMatch(t *testing.T) {
	impl.Reset()
	got, err := impl.NegotiateProto(impl.Handshake{Protos: []string{"chat"}}, []string{"chat", "superchat"})
	if err != nil {
		t.Fatalf("negotiate: %v", err)
	}
	if got != "chat" {
		t.Fatalf("want chat, got %q", got)
	}
}

func TestNegotiateProtoRejectsNoOverlap(t *testing.T) {
	impl.Reset()
	if _, err := impl.NegotiateProto(impl.Handshake{Protos: []string{"chat"}}, []string{"superchat"}); !errors.Is(err, impl.ErrProtoMismatch) {
		t.Fatalf("want ErrProtoMismatch, got %v", err)
	}
}

func TestNegotiateProtoRejectsMissingClientList(t *testing.T) {
	impl.Reset()
	if _, err := impl.NegotiateProto(impl.Handshake{}, []string{"chat"}); !errors.Is(err, impl.ErrNoProto) {
		t.Fatalf("want ErrNoProto, got %v", err)
	}
}

func TestAcceptWritesRFC6455Headers(t *testing.T) {
	impl.Reset()
	hdr, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-1"})
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got := hdr.Get("Sec-WebSocket-Accept"); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("wrong accept digest: %q", got)
	}
	if got := hdr.Get("Upgrade"); got != "websocket" {
		t.Fatalf("want Upgrade websocket, got %q", got)
	}
	if got := hdr.Get("Connection"); got != "Upgrade" {
		t.Fatalf("want Connection Upgrade, got %q", got)
	}
}

func TestAcceptSingleWinnerUnderConcurrency(t *testing.T) {
	impl.Reset()
	const n = 16
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-9"})
		}(i)
	}
	wg.Wait()
	okCount := 0
	for i, err := range errs {
		if err == nil {
			okCount++
			continue
		}
		if !errors.Is(err, impl.ErrAlreadyAccepted) {
			t.Fatalf("goroutine %d: want ErrAlreadyAccepted, got %v", i, err)
		}
	}
	if okCount != 1 {
		t.Fatalf("want exactly one winner, got %d", okCount)
	}
	hdr, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-9"})
	if !errors.Is(err, impl.ErrAlreadyAccepted) {
		t.Fatalf("want ErrAlreadyAccepted on replay, got %v", err)
	}
	if hdr != nil {
		t.Fatalf("rejected upgrade must not write headers, got %v", hdr)
	}
}

func TestAcceptRejectsOverConnLimit(t *testing.T) {
	impl.Reset()
	if err := impl.Configure(impl.WithMaxConns(1)); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if _, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-1"}); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if _, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-2"}); !errors.Is(err, impl.ErrTooManyConns) {
		t.Fatalf("want ErrTooManyConns, got %v", err)
	}
	if impl.Live() != 1 {
		t.Fatalf("want one live connection, got %d", impl.Live())
	}
}

func TestAuditSetsReasonBits(t *testing.T) {
	impl.Reset()
	empty, err := impl.Audit(impl.Handshake{})
	if err != nil {
		t.Fatalf("audit empty: %v", err)
	}
	if empty.OK || empty.Reason&impl.ReasonNoKey == 0 {
		t.Fatalf("want ReasonNoKey bit, got %+v", empty)
	}
	badKey, err := impl.Audit(impl.Handshake{Key: "bad", ConnID: "c-1"})
	if err != nil {
		t.Fatalf("audit bad key: %v", err)
	}
	if badKey.OK || badKey.Reason != impl.ReasonBadKey {
		t.Fatalf("want only ReasonBadKey, got %+v", badKey)
	}
	longProto, err := impl.Audit(impl.Handshake{
		Key:    sampleKey,
		ConnID: "c-1",
		Protos: []string{strings.Repeat("x", impl.DefaultMaxProtoLen+1)},
	})
	if err != nil {
		t.Fatalf("audit long proto: %v", err)
	}
	if longProto.OK || longProto.Reason != impl.ReasonProtoTooLong {
		t.Fatalf("want only ReasonProtoTooLong, got %+v", longProto)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	impl.Reset()
	if _, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-1"}); err != nil {
		t.Fatalf("accept: %v", err)
	}
	state, err := impl.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(state.Accepted) != 1 || state.Accepted[0] != "c-1" {
		t.Fatalf("want accepted c-1, got %+v", state.Accepted)
	}
	impl.Reset()
	if impl.Live() != 0 {
		t.Fatalf("reset must clear accepted connections, got %d", impl.Live())
	}
	if err := impl.Restore(state); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if impl.Live() != 1 {
		t.Fatalf("want one restored connection, got %d", impl.Live())
	}
	if _, err := impl.Accept(impl.Handshake{Key: sampleKey, ConnID: "c-1"}); !errors.Is(err, impl.ErrAlreadyAccepted) {
		t.Fatalf("restored connection must stay closed, got %v", err)
	}
	if err := impl.Restore(impl.ConnState{Accepted: []string{"a", "a"}}); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("want ErrBadState for duplicate conn ids, got %v", err)
	}
}

package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-15"
)

func TestSniffPNG(t *testing.T) {
	g := impl.NewGate()
	head := append([]byte("\x89PNG\r\n\x1a\n"), []byte("IHDR")...)
	u, err := g.Sniff(head)
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if u.Family != impl.FamilyPNG {
		t.Fatalf("want family png, got %q", u.Family)
	}
	if u.Digest == "" {
		t.Fatalf("want non-empty digest")
	}
	if u.Size != int64(len(head)) {
		t.Fatalf("want size %d, got %d", len(head), u.Size)
	}
}

func TestSniffPDF(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("%PDF-1.7\n1 0 obj\n"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if u.Family != impl.FamilyPDF {
		t.Fatalf("want family pdf, got %q", u.Family)
	}
}

func TestSniffZIPPlain(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("PK\x03\x04payload-without-container-markers"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if u.Family != impl.FamilyZIP {
		t.Fatalf("want family zip, got %q", u.Family)
	}
}

func TestSniffExecutable(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("MZ\x90\x00payload"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if u.Family != impl.FamilyExecutable {
		t.Fatalf("want family executable, got %q", u.Family)
	}
}

func TestSniffEmptyHead(t *testing.T) {
	g := impl.NewGate()
	if _, err := g.Sniff(nil); !errors.Is(err, impl.ErrEmptyHead) {
		t.Fatalf("want ErrEmptyHead, got %v", err)
	}
}

func TestSniffPolymorphic(t *testing.T) {
	g := impl.NewGate()
	head := []byte("GIF89a" + "abcdef" + "PK\x03\x04")
	u, err := g.Sniff(head)
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	if u.Family != impl.FamilyGIF {
		t.Fatalf("want family gif, got %q", u.Family)
	}
	if !u.Polymorphic {
		t.Fatalf("want polymorphic flag set")
	}
}

func TestDeclareSetsMime(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("\x89PNG\r\n\x1a\nIHDR"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	u, err = g.Declare(u, "image/png; charset=binary")
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	if u.Declared != "image/png" {
		t.Fatalf("want declared image/png, got %q", u.Declared)
	}
}

func TestDeclareRejectsEmpty(t *testing.T) {
	g := impl.NewGate()
	if _, err := g.Declare(impl.SniffedUpload{Family: impl.FamilyPNG}, "  "); !errors.Is(err, impl.ErrBadMime) {
		t.Fatalf("want ErrBadMime, got %v", err)
	}
}

func TestAdmitAllowsMatch(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("\x89PNG\r\n\x1a\nIHDR"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	u, err = g.Declare(u, "image/png")
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	v, err := g.Admit(u, impl.Policy{Allowed: []string{"image/png"}})
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	if !v.Allowed {
		t.Fatalf("want allowed, got %+v", v)
	}
	if v.Path != "" {
		t.Fatalf("want empty quarantine path, got %q", v.Path)
	}
}

func TestAdmitRejectsMismatch(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("\xff\xd8\xff\xe0payload"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	u, err = g.Declare(u, "image/png")
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	v, err := g.Admit(u, impl.Policy{Allowed: []string{"image/png"}})
	if !errors.Is(err, impl.ErrTypeMismatch) {
		t.Fatalf("want ErrTypeMismatch, got %v", err)
	}
	if v.Allowed {
		t.Fatalf("want rejected, got %+v", v)
	}
}

func TestAdmitRejectsExecutable(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("MZ\x90\x00payload"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	u, err = g.Declare(u, "image/png")
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	if _, err := g.Admit(u, impl.Policy{Allowed: []string{"image/png"}}); !errors.Is(err, impl.ErrExecutableRejected) {
		t.Fatalf("want ErrExecutableRejected, got %v", err)
	}
}

func TestAdmitRejectsPolymorphic(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Sniff([]byte("GIF89a" + "abcdef" + "PK\x03\x04"))
	if err != nil {
		t.Fatalf("sniff: %v", err)
	}
	u, err = g.Declare(u, "image/gif")
	if err != nil {
		t.Fatalf("declare: %v", err)
	}
	if _, err := g.Admit(u, impl.Policy{Allowed: []string{"image/gif"}}); !errors.Is(err, impl.ErrPolymorphic) {
		t.Fatalf("want ErrPolymorphic, got %v", err)
	}
}

func TestRescanDigestAndSize(t *testing.T) {
	g := impl.NewGate()
	u, err := g.Rescan(strings.NewReader("hello world"), impl.SniffedUpload{})
	if err != nil {
		t.Fatalf("rescan: %v", err)
	}
	if u.Size != 11 {
		t.Fatalf("want size 11, got %d", u.Size)
	}
	const want = "b94d27b9934d3e08a52e52d7da7dabfac484efe37a5380ee9088f7ace2efcde9"
	if u.Digest != want {
		t.Fatalf("want digest %s, got %s", want, u.Digest)
	}
}

func TestQuarantineDedupes(t *testing.T) {
	g := impl.NewGate()
	u := impl.SniffedUpload{Digest: "d0d0d0", Family: impl.FamilyPNG}
	first, err := g.Quarantine(u)
	if err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if first == "" {
		t.Fatalf("want non-empty path")
	}
	second, err := g.Quarantine(u)
	if err != nil {
		t.Fatalf("second quarantine: %v", err)
	}
	if second != first {
		t.Fatalf("want same path %q, got %q", first, second)
	}
	if got := g.Entries(); got != 1 {
		t.Fatalf("want 1 entry, got %d", got)
	}
	const workers = 8
	paths := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := g.Quarantine(u)
			paths <- p
			errs <- err
		}()
	}
	wg.Wait()
	close(paths)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent quarantine: %v", err)
		}
	}
	for p := range paths {
		if p != first {
			t.Fatalf("want path %q, got %q", first, p)
		}
	}
	if got := g.Entries(); got != 1 {
		t.Fatalf("want 1 entry after concurrent quarantine, got %d", got)
	}
}

func TestSnapshotRestoreQuarantine(t *testing.T) {
	g := impl.NewGate()
	if _, err := g.Quarantine(impl.SniffedUpload{Digest: "aaaa", Family: impl.FamilyPNG}); err != nil {
		t.Fatalf("quarantine a: %v", err)
	}
	st, err := g.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if _, err := g.Quarantine(impl.SniffedUpload{Digest: "bbbb", Family: impl.FamilyPDF}); err != nil {
		t.Fatalf("quarantine b: %v", err)
	}
	if got := g.Entries(); got != 2 {
		t.Fatalf("want 2 entries, got %d", got)
	}
	if err := g.Restore(st); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := g.Entries(); got != 1 {
		t.Fatalf("want 1 entry after restore, got %d", got)
	}
	path, err := g.Quarantine(impl.SniffedUpload{Digest: "aaaa", Family: impl.FamilyPNG})
	if err != nil {
		t.Fatalf("re-quarantine a: %v", err)
	}
	if path == "" {
		t.Fatalf("want non-empty path after restore")
	}
}

package task

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	impl "gsb/batch53-go-game-c-16"
)

func sinkPolicy() impl.RotatePolicy {
	return impl.RotatePolicy{
		ChunkFrames:   4,
		MaxOpen:       1,
		MaxChunkBytes: 1 << 20,
		DiskQuota:     1 << 20,
	}
}

func mustOpen(t *testing.T, dir string, p impl.RotatePolicy) *impl.ChunkSink {
	t.Helper()
	s, err := impl.Open(dir, p)
	if err != nil {
		t.Fatalf("open sink: %v", err)
	}
	return s
}

func TestOpenRejectsEmptyDir(t *testing.T) {
	if _, err := impl.Open("", sinkPolicy()); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("want ErrInvalidPolicy, got %v", err)
	}
}

func TestOpenRejectsZeroChunkFrames(t *testing.T) {
	p := sinkPolicy()
	p.ChunkFrames = 0
	if _, err := impl.Open(t.TempDir(), p); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("want ErrInvalidPolicy, got %v", err)
	}
}

func TestWriteRejectsPartialSampleFrame(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Write(make([]byte, 7)); !errors.Is(err, impl.ErrPartialFrame) {
		t.Fatalf("want ErrPartialFrame, got %v", err)
	}
	if got := s.PendingBytes(); got != 0 {
		t.Fatalf("rejected write must not buffer data, got %d bytes", got)
	}
}

func TestWriteAccumulatesPendingBytes(t *testing.T) {
	p := sinkPolicy()
	p.ChunkFrames = 8
	s := mustOpen(t, t.TempDir(), p)
	if err := s.Write(make([]byte, 4)); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := s.Write(make([]byte, 8)); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := s.PendingBytes(); got != 12 {
		t.Fatalf("want 12 pending bytes, got %d", got)
	}
	if n := len(s.Chunks()); n != 0 {
		t.Fatalf("no chunk must be committed before the threshold, got %d", n)
	}
}

func TestWriteAutoRotatesAtChunkLimit(t *testing.T) {
	p := sinkPolicy()
	p.ChunkFrames = 3
	s := mustOpen(t, t.TempDir(), p)
	if err := s.Write(make([]byte, 12)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := s.PendingBytes(); got != 0 {
		t.Fatalf("auto rotate must flush pending bytes, got %d", got)
	}
	chunks := s.Chunks()
	if len(chunks) != 1 {
		t.Fatalf("want 1 committed chunk, got %d", len(chunks))
	}
	if chunks[0].Seq != 1 || chunks[0].Bytes != 12 || chunks[0].Frames != 3 {
		t.Fatalf("unexpected chunk info: %+v", chunks[0])
	}
	info, err := os.Stat(chunks[0].Path)
	if err != nil {
		t.Fatalf("stat chunk: %v", err)
	}
	if info.Size() != 12 {
		t.Fatalf("want 12 bytes on disk, got %d", info.Size())
	}
}

func TestRotateWithoutForceRejectsPartialChunk(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Write(make([]byte, 8)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := s.Rotate(false); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("want ErrNotReady, got %v", err)
	}
	if n := len(s.Chunks()); n != 0 {
		t.Fatalf("partial chunk must stay uncommitted, got %d chunks", n)
	}
}

func TestRotateForceCommitsPartialChunk(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Write(make([]byte, 8)); err != nil {
		t.Fatalf("write: %v", err)
	}
	info, err := s.Rotate(true)
	if err != nil {
		t.Fatalf("forced rotate: %v", err)
	}
	if info.Seq != 1 || info.Bytes != 8 || info.Frames != 2 {
		t.Fatalf("unexpected chunk info: %+v", info)
	}
	stat, err := os.Stat(info.Path)
	if err != nil {
		t.Fatalf("stat chunk: %v", err)
	}
	if stat.Size() != 8 {
		t.Fatalf("want 8 bytes on disk, got %d", stat.Size())
	}
	if got := s.PendingBytes(); got != 0 {
		t.Fatalf("forced rotate must flush pending bytes, got %d", got)
	}
}

func TestRotateProducesMonotonicSeq(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Write(make([]byte, 8)); err != nil {
		t.Fatalf("first write: %v", err)
	}
	first, err := s.Rotate(true)
	if err != nil {
		t.Fatalf("first rotate: %v", err)
	}
	if err := s.Write(make([]byte, 4)); err != nil {
		t.Fatalf("second write: %v", err)
	}
	second, err := s.Rotate(true)
	if err != nil {
		t.Fatalf("second rotate: %v", err)
	}
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("want seq 1 then 2, got %d then %d", first.Seq, second.Seq)
	}
	if first.Path == second.Path {
		t.Fatalf("rotated chunks must not reuse a path: %q", first.Path)
	}
	if n := s.NextSeq(); n != 3 {
		t.Fatalf("want next seq 3, got %d", n)
	}
}

func TestSyncWithoutPendingIsNoop(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Sync(); err != nil {
		t.Fatalf("sync on empty sink: %v", err)
	}
}

func TestWriteRejectsOverDiskQuota(t *testing.T) {
	p := sinkPolicy()
	p.DiskQuota = 8
	s := mustOpen(t, t.TempDir(), p)
	if err := s.Write(make([]byte, 12)); !errors.Is(err, impl.ErrDiskQuota) {
		t.Fatalf("want ErrDiskQuota, got %v", err)
	}
	if got := s.PendingBytes(); got != 0 {
		t.Fatalf("rejected write must not buffer data, got %d bytes", got)
	}
	if n := len(s.Chunks()); n != 0 {
		t.Fatalf("rejected write must not commit a chunk, got %d", n)
	}
}

func TestChunksListsCommittedChunks(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	for i := 0; i < 2; i++ {
		if err := s.Write(make([]byte, 8)); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		if _, err := s.Rotate(true); err != nil {
			t.Fatalf("rotate %d: %v", i, err)
		}
	}
	chunks := s.Chunks()
	if len(chunks) != 2 {
		t.Fatalf("want 2 committed chunks, got %d", len(chunks))
	}
	if chunks[0].Seq != 1 || chunks[1].Seq != 2 {
		t.Fatalf("unexpected chunk sequence: %+v", chunks)
	}
}

func TestRecoverTruncatesResidualTemp(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chunk_000002.pcm"), make([]byte, 12), 0o644); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}
	temp := filepath.Join(dir, "chunk_000003.part")
	if err := os.WriteFile(temp, []byte{1, 2, 3, 4, 5, 6, 7}, 0o644); err != nil {
		t.Fatalf("seed temp chunk: %v", err)
	}
	report, err := impl.Recover(dir)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if report.NextSeq != 3 {
		t.Fatalf("want next seq 3, got %d", report.NextSeq)
	}
	if report.RecoveredChunks != 1 {
		t.Fatalf("want 1 recovered chunk, got %d", report.RecoveredChunks)
	}
	if report.TruncatedFiles != 1 || report.TruncatedBytes != 3 {
		t.Fatalf("unexpected truncation report: %+v", report)
	}
	stat, err := os.Stat(temp)
	if err != nil {
		t.Fatalf("stat truncated temp: %v", err)
	}
	if stat.Size() != 4 {
		t.Fatalf("want temp truncated to 4 bytes, got %d", stat.Size())
	}
}

func TestOpenContinuesAfterExistingChunks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chunk_000004.pcm"), make([]byte, 8), 0o644); err != nil {
		t.Fatalf("seed chunk: %v", err)
	}
	s := mustOpen(t, dir, sinkPolicy())
	if n := s.NextSeq(); n != 5 {
		t.Fatalf("want next seq 5, got %d", n)
	}
}

func TestSnapshotRestoreKeepsSeqAndPending(t *testing.T) {
	dir := t.TempDir()
	src := mustOpen(t, dir, sinkPolicy())
	if err := src.Write(make([]byte, 8)); err != nil {
		t.Fatalf("write: %v", err)
	}
	snap := src.Snapshot()
	if snap.PendingBytes != 8 || snap.Seq != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	dst := mustOpen(t, dir, sinkPolicy())
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := dst.PendingBytes(); got != 8 {
		t.Fatalf("restored pending bytes: want 8, got %d", got)
	}
	if got := dst.NextSeq(); got != snap.Seq {
		t.Fatalf("restored next seq: want %d, got %d", snap.Seq, got)
	}
}

func TestCloseCommitsPendingChunk(t *testing.T) {
	s := mustOpen(t, t.TempDir(), sinkPolicy())
	if err := s.Write(make([]byte, 8)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got := s.PendingBytes(); got != 0 {
		t.Fatalf("close must commit pending bytes, got %d", got)
	}
	chunks := s.Chunks()
	if len(chunks) != 1 || chunks[0].Bytes != 8 {
		t.Fatalf("unexpected chunks after close: %+v", chunks)
	}
}

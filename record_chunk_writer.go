package task

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// SampleFrameBytes 是一个 16 位立体声样本帧的字节数。
const SampleFrameBytes = 4

var (
	ErrInvalidPolicy = errors.New("invalid rotate policy")
	ErrPartialFrame  = errors.New("partial sample frame")
	ErrDiskQuota     = errors.New("disk quota exceeded")
	ErrNotReady      = errors.New("no pending samples to commit")
	ErrBadSnapshot   = errors.New("inconsistent sink state")
	ErrClosed        = errors.New("sink closed")
)

// RotatePolicy 配置分片帧数、同时打开分片数、单分片字节上限与磁盘额度。
type RotatePolicy struct {
	ChunkFrames   int
	MaxOpen       int
	MaxChunkBytes int
	DiskQuota     int64
}

// ChunkInfo 描述一个已经原子提交的录音分片。
type ChunkInfo struct {
	Seq    uint32
	Path   string
	Bytes  int64
	Frames int
}

// RecoveryReport 是恢复扫描的结果。
type RecoveryReport struct {
	NextSeq         uint32
	RecoveredChunks int
	TruncatedFiles  int
	TruncatedBytes  int64
}

// SinkState 是录音分片写入器的可恢复状态。
type SinkState struct {
	Seq          uint32
	PendingBytes int
	TotalBytes   int64
	TempPath     string
	Chunks       []ChunkInfo
}

// ChunkSink 把录音流切成有序分片并原子提交。
type ChunkSink struct {
	mu         sync.Mutex
	dir        string
	policy     RotatePolicy
	chunkLimit int
	nextSeq    uint32
	pending    int
	totalBytes int64
	tempPath   string
	tempFile   *os.File
	chunks     []ChunkInfo
	closed     bool
}

// Open 在目录上建立录音分片写入器。
func Open(dir string, policy RotatePolicy) (*ChunkSink, error) {
	if dir == "" || policy.ChunkFrames <= 0 || policy.DiskQuota <= 0 {
		return nil, ErrInvalidPolicy
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrInvalidPolicy
	}
	maxSeq, err := scanMaxSeq(dir)
	if err != nil {
		return nil, err
	}
	return &ChunkSink{
		dir:        dir,
		policy:     policy,
		chunkLimit: chunkByteLimit(policy),
		nextSeq:    maxSeq + 1,
	}, nil
}

// Write 追加一段录音数据。
func (s *ChunkSink) Write(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	if len(pcm)%SampleFrameBytes != 0 {
		return ErrPartialFrame
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}

	// 硬限制先于任何写入校验：额度不足时既不缓冲也不产生临时文件。
	if s.totalBytes+int64(len(pcm)) > s.policy.DiskQuota {
		return ErrDiskQuota
	}

	off := 0
	for off < len(pcm) {
		if err := s.ensureTempLocked(); err != nil {
			return err
		}
		room := s.chunkLimit - s.pending
		n := len(pcm) - off
		if n > room {
			n = room
		}
		if _, err := s.tempFile.Write(pcm[off : off+n]); err != nil {
			return err
		}
		s.pending += n
		s.totalBytes += int64(n)
		off += n
		if s.pending >= s.chunkLimit {
			if _, err := s.commitLocked(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Rotate 提交当前临时分片，force 为真时允许提交未满阈值的分片。
func (s *ChunkSink) Rotate(force bool) (ChunkInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ChunkInfo{}, ErrClosed
	}
	if s.pending == 0 {
		// 没有待提交数据时永远不产生空分片。
		return ChunkInfo{}, ErrNotReady
	}
	if !force && s.pending < s.chunkLimit {
		return ChunkInfo{}, ErrNotReady
	}
	return s.commitLocked()
}

// Sync 把未提交的数据刷到磁盘。
func (s *ChunkSink) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.tempFile == nil || s.pending == 0 {
		return nil
	}
	return s.tempFile.Sync()
}

// Recover 扫描目录，恢复序号并截断崩溃残留的临时分片。
func Recover(dir string) (RecoveryReport, error) {
	if dir == "" {
		return RecoveryReport{}, ErrInvalidPolicy
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return RecoveryReport{}, err
	}

	report := RecoveryReport{NextSeq: 1}
	var maxSeq uint32
	var partPaths []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() {
			if seq, ok := parseChunkName(name); ok {
				report.RecoveredChunks++
				if seq > maxSeq {
					maxSeq = seq
				}
				continue
			}
			if strings.HasSuffix(name, ".part") {
				partPaths = append(partPaths, filepath.Join(dir, name))
			}
		}
	}
	if report.RecoveredChunks > 0 {
		report.NextSeq = maxSeq + 1
	}

	for _, path := range partPaths {
		info, err := os.Stat(path)
		if err != nil {
			return RecoveryReport{}, err
		}
		size := info.Size()
		dropped := size % SampleFrameBytes
		if dropped == 0 {
			continue
		}
		if err := os.Truncate(path, size-dropped); err != nil {
			return RecoveryReport{}, err
		}
		report.TruncatedFiles++
		report.TruncatedBytes += dropped
	}
	return report, nil
}

// PendingBytes 返回尚未提交的字节数。
func (s *ChunkSink) PendingBytes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

// Snapshot 导出一份可恢复的写入器状态。
func (s *ChunkSink) Snapshot() SinkState {
	s.mu.Lock()
	defer s.mu.Unlock()
	chunks := make([]ChunkInfo, len(s.chunks))
	copy(chunks, s.chunks)
	return SinkState{
		Seq:          s.nextSeq,
		PendingBytes: s.pending,
		TotalBytes:   s.totalBytes,
		TempPath:     s.tempPath,
		Chunks:       chunks,
	}
}

// Restore 用快照整体替换当前状态。
func (s *ChunkSink) Restore(st SinkState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.Seq == 0 || st.PendingBytes < 0 || st.PendingBytes%SampleFrameBytes != 0 {
		return ErrBadSnapshot
	}
	if st.TotalBytes < 0 || st.TotalBytes > s.policy.DiskQuota {
		return ErrBadSnapshot
	}
	for idx, info := range st.Chunks {
		if info.Seq != uint32(idx+1) || info.Bytes < 0 || info.Bytes/SampleFrameBytes != int64(info.Frames) {
			return ErrBadSnapshot
		}
	}

	var tempFile *os.File
	tempPath := st.TempPath
	if st.PendingBytes > 0 {
		if tempPath == "" || filepath.Dir(tempPath) != s.dir {
			return ErrBadSnapshot
		}
		info, err := os.Stat(tempPath)
		if err != nil {
			return ErrBadSnapshot
		}
		if info.Size() != int64(st.PendingBytes) || info.IsDir() {
			return ErrBadSnapshot
		}
		if s.tempFile != nil {
			_ = s.tempFile.Close()
			s.tempFile = nil
			s.tempPath = ""
		}
		tempFile, err = os.OpenFile(tempPath, os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return ErrBadSnapshot
		}
	}

	chunks := make([]ChunkInfo, len(st.Chunks))
	copy(chunks, st.Chunks)
	s.nextSeq = st.Seq
	s.pending = st.PendingBytes
	s.totalBytes = st.TotalBytes
	s.tempPath = tempPath
	s.tempFile = tempFile
	s.chunks = chunks
	s.closed = false
	return nil
}

// Close 提交未完成的分片并关闭写入器。
func (s *ChunkSink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if s.pending > 0 {
		if _, err := s.commitLocked(); err != nil {
			return err
		}
	}
	s.closed = true
	return nil
}

// Chunks 返回已经提交的分片列表。
func (s *ChunkSink) Chunks() []ChunkInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	chunks := make([]ChunkInfo, len(s.chunks))
	copy(chunks, s.chunks)
	return chunks
}

// NextSeq 返回下一个分片序号。
func (s *ChunkSink) NextSeq() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextSeq
}

// chunkByteLimit 返回自动提交阈值 min(ChunkFrames*4, MaxChunkBytes)，
// 并向下对齐到完整采样帧，保证阈值始终是正整数帧。
func chunkByteLimit(policy RotatePolicy) int {
	limit := policy.ChunkFrames * SampleFrameBytes
	if policy.MaxChunkBytes > 0 && policy.MaxChunkBytes < limit {
		limit = policy.MaxChunkBytes
	}
	limit = limit / SampleFrameBytes * SampleFrameBytes
	if limit < SampleFrameBytes {
		limit = SampleFrameBytes
	}
	return limit
}

// scanMaxSeq 扫描目录中约定命名的分片，返回最大序号；没有分片时返回 0。
// 序号空洞不补号，下一个序号一律取最大序号加一，与 Recover 口径一致。
func scanMaxSeq(dir string) (uint32, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var maxSeq uint32
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		if seq, ok := parseChunkName(entry.Name()); ok && seq > maxSeq {
			maxSeq = seq
		}
	}
	return maxSeq, nil
}

// parseChunkName 只认 chunk_%06d.pcm 约定命名，其它文件一律忽略。
func parseChunkName(name string) (uint32, bool) {
	const prefix, suffix = "chunk_", ".pcm"
	if len(name) != len(prefix)+6+len(suffix) ||
		!strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return 0, false
	}
	num := name[len(prefix) : len(name)-len(suffix)]
	for _, ch := range num {
		if ch < '0' || ch > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseUint(num, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(value), true
}

// ensureTempLocked 创建唯一的未提交临时分片，同一时刻至多一个。
func (s *ChunkSink) ensureTempLocked() error {
	if s.tempFile != nil {
		return nil
	}
	path := filepath.Join(s.dir, fmt.Sprintf("chunk_%06d.part", s.nextSeq))
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		// 该序号尚无已提交分片（扫描口径保证），命中同名文件只能是
		// 崩溃残留的临时分片（含零字节文件），清掉后重建，避免永久卡死。
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
	}
	s.tempFile = file
	s.tempPath = path
	return nil
}

// commitLocked 先刷盘再原子改名，提交后序号立即前移，绝不复用。
func (s *ChunkSink) commitLocked() (ChunkInfo, error) {
	if s.tempFile == nil || s.pending == 0 {
		return ChunkInfo{}, ErrNotReady
	}
	if err := s.tempFile.Sync(); err != nil {
		return ChunkInfo{}, err
	}
	if err := s.tempFile.Close(); err != nil {
		return ChunkInfo{}, err
	}
	seq := s.nextSeq
	finalPath := filepath.Join(s.dir, fmt.Sprintf("chunk_%06d.pcm", seq))
	if err := os.Rename(s.tempPath, finalPath); err != nil {
		return ChunkInfo{}, err
	}

	info := ChunkInfo{
		Seq:    seq,
		Path:   finalPath,
		Bytes:  int64(s.pending),
		Frames: s.pending / SampleFrameBytes,
	}
	s.chunks = append(s.chunks, info)
	s.nextSeq++
	s.pending = 0
	s.tempFile = nil
	s.tempPath = ""
	return info, nil
}

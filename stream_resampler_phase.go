package task

import (
	"errors"
	"sync"
)

var (
	// ErrInvalidRate 表示输入或输出采样率不可用。
	ErrInvalidRate = errors.New("invalid sample rate")
	// ErrInvalidConfig 表示声道数、队列上限等配置不合法。
	ErrInvalidConfig = errors.New("invalid config")
	// ErrNotConfigured 表示尚未完成参数配置。
	ErrNotConfigured = errors.New("not configured")
	// ErrBackpressure 表示输入队列占用已达上限。
	ErrBackpressure = errors.New("input queue full")
	// ErrFrameAlign 表示样本数不是声道数的整数倍。
	ErrFrameAlign = errors.New("frame size mismatch")
)

// Config 描述流式重采样的初始参数。
type Config struct {
	InRate     int
	OutRate    int
	Channels   int
	QueueLimit int
}

// ResamplerStats 是重采样器的累计计数。
type ResamplerStats struct {
	InSamples  int64
	OutSamples int64
	PhaseSteps int64
	Queued     int
}

// Resampler 是定点相位累加的流式重采样器。
type Resampler struct {
	mu sync.Mutex

	cfg        Config
	configured bool
	closed     bool

	queue  []int16
	qStart int64

	inFrames   int64
	outFrames  int64
	inSamples  int64
	outSamples int64
	phaseSteps int64

	phase       int64
	nextSrc     int64
	limitFrames int64
}

// NewResampler 按初始配置构造重采样器。
func NewResampler(cfg Config) (*Resampler, error) {
	if err := validateRates(cfg.InRate, cfg.OutRate); err != nil {
		return nil, err
	}
	if err := validateConfig(cfg.Channels, cfg.QueueLimit); err != nil {
		return nil, err
	}

	return &Resampler{
		cfg:        cfg,
		configured: true,
	}, nil
}

// Configure 重新设置输入率、输出率与声道数。
func (r *Resampler) Configure(inRate, outRate, channels int) error {
	if err := validateRates(inRate, outRate); err != nil {
		return err
	}
	if err := validateConfig(channels, 1); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg.InRate = inRate
	r.cfg.OutRate = outRate
	r.cfg.Channels = channels
	r.configured = true
	r.closed = false
	r.resetStateLocked()
	return nil
}

// Write 追加一段交织排列的 PCM 样本。
func (r *Resampler) Write(pcm []int16) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed || !r.configured {
		return ErrNotConfigured
	}
	if len(pcm)%r.cfg.Channels != 0 {
		return ErrFrameAlign
	}
	if len(pcm) == 0 {
		return nil
	}

	frames := len(pcm) / r.cfg.Channels
	pending := len(r.queue) / r.cfg.Channels
	if frames > r.cfg.QueueLimit-pending {
		return ErrBackpressure
	}

	r.queue = append(r.queue, pcm...)
	r.inFrames += int64(frames)
	r.inSamples += int64(len(pcm))
	r.dropBeforeLocked(r.nextSrc)

	limit := mulDivFloor(r.inFrames, int64(r.cfg.OutRate), int64(r.cfg.InRate))
	if limit > r.limitFrames {
		r.limitFrames = limit
	}
	return nil
}

// Read 从输出侧取走样本，返回实际写入 dst 的样本数。
func (r *Resampler) Read(dst []int16) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed || !r.configured {
		return 0, ErrNotConfigured
	}
	if len(dst)%r.cfg.Channels != 0 {
		return 0, ErrFrameAlign
	}

	frames := int64(len(dst) / r.cfg.Channels)
	if available := r.limitFrames - r.outFrames; frames > available {
		frames = available
	}
	if frames <= 0 {
		return 0, nil
	}

	channels := r.cfg.Channels
	written := 0
	for i := int64(0); i < frames; i++ {
		r.dropBeforeLocked(r.nextSrc)
		if len(r.queue) < channels {
			break
		}

		copy(dst[written:written+channels], r.queue[:channels])
		written += channels

		r.phase += int64(r.cfg.InRate)
		if r.phase >= int64(r.cfg.OutRate) {
			advance := r.phase / int64(r.cfg.OutRate)
			r.phase %= int64(r.cfg.OutRate)
			r.nextSrc += advance
		}
		r.dropBeforeLocked(r.nextSrc)

		r.outFrames++
		r.outSamples += int64(channels)
		r.phaseSteps++
	}

	return written, nil
}

// Flush 用零阶保持补齐尾部并按累计输入帧数确定总输出样本数。
func (r *Resampler) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed || !r.configured {
		return ErrNotConfigured
	}

	limit := mulDivCeil(r.inFrames, int64(r.cfg.OutRate), int64(r.cfg.InRate))
	if limit < r.limitFrames {
		limit = r.limitFrames
	}
	if limit < r.outFrames {
		limit = r.outFrames
	}
	r.limitFrames = limit
	return nil
}

// Reset 清空相位、队列与统计，但保留已配置的参数。
func (r *Resampler) Reset() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return ErrNotConfigured
	}
	r.resetStateLocked()
	return nil
}

// PendingInput 返回尚未消费的输入帧数。
func (r *Resampler) PendingInput() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.configured || r.closed {
		return 0
	}
	if pending := r.inFrames - r.nextSrc; pending > 0 {
		return int(pending)
	}
	return 0
}

// Available 返回当前可直接产出的输出样本数。
func (r *Resampler) Available() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.configured || r.closed {
		return 0
	}
	frames := r.limitFrames - r.outFrames
	if frames <= 0 {
		return 0
	}
	return int(frames) * r.cfg.Channels
}

// Stats 返回累计计数。
func (r *Resampler) Stats() ResamplerStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	queued := 0
	if r.configured && !r.closed {
		if pending := r.inFrames - r.nextSrc; pending > 0 {
			queued = int(pending)
		}
	}
	return ResamplerStats{
		InSamples:  r.inSamples,
		OutSamples: r.outSamples,
		PhaseSteps: r.phaseSteps,
		Queued:     queued,
	}
}

// SetQueueLimit 设置输入队列的帧数上限。
func (r *Resampler) SetQueueLimit(frames int) error {
	if frames <= 0 {
		return ErrInvalidConfig
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg.QueueLimit = frames
	return nil
}

// Close 释放重采样器。
func (r *Resampler) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil
	}
	r.queue = nil
	r.qStart = 0
	r.configured = false
	r.closed = true
	return nil
}

func (r *Resampler) resetStateLocked() {
	r.queue = nil
	r.qStart = 0
	r.inFrames = 0
	r.outFrames = 0
	r.inSamples = 0
	r.outSamples = 0
	r.phaseSteps = 0
	r.phase = 0
	r.nextSrc = 0
	r.limitFrames = 0
}

func (r *Resampler) dropBeforeLocked(frame int64) {
	if frame <= r.qStart {
		return
	}
	if r.inFrames <= r.qStart {
		return
	}

	drop := frame - r.qStart
	if pending := r.inFrames - r.qStart; drop > pending {
		drop = pending
	}
	r.queue = r.queue[int(drop)*r.cfg.Channels:]
	r.qStart += drop
}

func validateRates(inRate, outRate int) error {
	if inRate <= 0 || outRate <= 0 {
		return ErrInvalidRate
	}
	return nil
}

func validateConfig(channels, queueLimit int) error {
	if channels < 1 || channels > 8 || queueLimit <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

func mulDivFloor(value, numerator, denominator int64) int64 {
	q := value / denominator
	rem := value % denominator
	return q*numerator + rem*numerator/denominator
}

func mulDivCeil(value, numerator, denominator int64) int64 {
	q := value / denominator
	rem := value % denominator
	scaled := rem * numerator
	result := q*numerator + scaled/denominator
	if scaled%denominator != 0 {
		result++
	}
	return result
}

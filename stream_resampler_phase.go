package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg Config
}

// NewResampler 按初始配置构造重采样器。
func NewResampler(cfg Config) (*Resampler, error) {
	return &Resampler{cfg: cfg}, nil
}

// Configure 重新设置输入率、输出率与声道数。
func (r *Resampler) Configure(inRate, outRate, channels int) error {
	return errNotImplemented
}

// Write 追加一段交织排列的 PCM 样本。
func (r *Resampler) Write(pcm []int16) error {
	return errNotImplemented
}

// Read 从输出侧取走样本，返回实际写入 dst 的样本数。
func (r *Resampler) Read(dst []int16) (int, error) {
	return 0, errNotImplemented
}

// Flush 用零阶保持补齐尾部并按累计输入帧数确定总输出样本数。
func (r *Resampler) Flush() error {
	return errNotImplemented
}

// Reset 清空相位、队列与统计，但保留已配置的参数。
func (r *Resampler) Reset() error {
	return errNotImplemented
}

// PendingInput 返回尚未消费的输入帧数。
func (r *Resampler) PendingInput() int {
	return 0
}

// Available 返回当前可直接产出的输出样本数。
func (r *Resampler) Available() int {
	return 0
}

// Stats 返回累计计数。
func (r *Resampler) Stats() ResamplerStats {
	return ResamplerStats{}
}

// SetQueueLimit 设置输入队列的帧数上限。
func (r *Resampler) SetQueueLimit(frames int) error {
	return errNotImplemented
}

// Close 释放重采样器。
func (r *Resampler) Close() error {
	return errNotImplemented
}

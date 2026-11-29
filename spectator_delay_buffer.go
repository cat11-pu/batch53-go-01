package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConfig  = errors.New("invalid config")
	ErrInvalidDelay   = errors.New("invalid delay")
	ErrOutOfOrder     = errors.New("event seq out of order")
	ErrDuplicateEvent = errors.New("duplicate event")
	ErrBufferFull     = errors.New("buffer full")
	ErrUnknownEvent   = errors.New("unknown event")
	ErrUnknownViewer  = errors.New("unknown viewer")
)

// ViewerID 是观众编号。
type ViewerID string

// EventID 是观战事件编号。
type EventID string

// SpectateEvent 是一条观战事件。
type SpectateEvent struct {
	ID      EventID
	Seq     int64
	Kind    string
	Payload string
	At      int64
	Key     bool
}

// DelayConfig 是延迟缓冲配置。
type DelayConfig struct {
	DefaultDelay time.Duration
	MinDelay     time.Duration
	MaxDelay     time.Duration
	MaxBytes     int
	CursorTTL    time.Duration
}

// CursorInfo 是单个观众的播放游标。
type CursorInfo struct {
	Viewer ViewerID
	Head   int64
	Pos    int64
	Delay  time.Duration
	Alive  bool
}

// SpectatorFrame 是缓冲内一帧事件的视图。
type SpectatorFrame struct {
	EventID  EventID
	Seq      int64
	Bytes    int
	Key      bool
	Consumed int
}

// DelayBuffer 负责观战事件的延迟播放与缓冲裁剪。
type DelayBuffer struct {
	cfg DelayConfig
}

func NewDelayBuffer(cfg DelayConfig) *DelayBuffer {
	return &DelayBuffer{cfg: cfg}
}

func (b *DelayBuffer) Push(ev SpectateEvent, now int64) error {
	return errNotImplemented
}

func (b *DelayBuffer) Poll(viewer ViewerID, now int64) []SpectateEvent {
	return nil
}

func (b *DelayBuffer) SetDelay(viewer ViewerID, d time.Duration) error {
	return errNotImplemented
}

func (b *DelayBuffer) MarkKey(evID EventID) error {
	return errNotImplemented
}

func (b *DelayBuffer) Trim(now int64) int {
	return 0
}

func (b *DelayBuffer) Cursor(viewer ViewerID) CursorInfo {
	return CursorInfo{}
}

func (b *DelayBuffer) Cursors() []CursorInfo {
	return nil
}

func (b *DelayBuffer) Leave(viewer ViewerID, now int64) error {
	return errNotImplemented
}

func (b *DelayBuffer) Len() int {
	return 0
}

func (b *DelayBuffer) Bytes() int {
	return 0
}

func (b *DelayBuffer) Head() int64 {
	return 0
}

func (b *DelayBuffer) Frames() []SpectatorFrame {
	return nil
}

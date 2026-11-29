package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTexture  = errors.New("invalid texture")
	ErrInvalidPage     = errors.New("invalid page")
	ErrInvalidPriority = errors.New("invalid priority")
	ErrUnknownTicket   = errors.New("unknown ticket")
	ErrStaleTicket     = errors.New("stale ticket")
	ErrTicketState     = errors.New("ticket state conflict")
	ErrResidentFull    = errors.New("resident full")
	ErrNoResidentPage  = errors.New("no resident page")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// PageState 是纹理页票据的状态。
type PageState int

const (
	PagePending PageState = iota + 1
	PageResident
	PageCancelled
)

// PageTicket 是一次页请求的票据。
type PageTicket struct {
	TexID uint32
	Mip   int
	Page  int
	Gen   uint64
}

// PageRef 指向一张驻留页。
type PageRef struct {
	TexID    uint32
	Mip      int
	Page     int
	Priority int
	Gen      uint64
}

// PageData 是回包里的页数据。
type PageData struct {
	Bytes []byte
}

// StreamCaps 是流式加载的硬上限。
type StreamCaps struct {
	MaxResident         int
	MaxPerTexture       int
	MaxEvictPerComplete int
}

// StreamStats 是流式加载计数。
type StreamStats struct {
	Pending       int
	Resident      int
	Deferred      int
	DeferredSlots int
	Completed     int
	Dropped       int
	Evicted       int
}

// StreamSnapshot 是可导出的流式状态。
type StreamSnapshot struct {
	NextGen  uint64
	Tickets  []PageTicket
	Resident []PageRef
}

// TextureStreamer 维护纹理页从请求到驻留的状态机。
type TextureStreamer struct {
	mu   sync.Mutex
	caps StreamCaps
}

// NewStreamer 建立流式加载器。
func NewStreamer(caps StreamCaps) *TextureStreamer {
	return &TextureStreamer{caps: caps}
}

// Request 为一张页申请票据。
func (s *TextureStreamer) Request(texID uint32, mip, page int, priority int) (PageTicket, error) {
	return PageTicket{}, errNotImplemented
}

// Cancel 取消一张等待中的票据。
func (s *TextureStreamer) Cancel(ticket PageTicket) error {
	return errNotImplemented
}

// Complete 把回包数据落成一页驻留数据。
func (s *TextureStreamer) Complete(ticket PageTicket, data PageData) error {
	return errNotImplemented
}

// Resident 返回某纹理已驻留的页。
func (s *TextureStreamer) Resident(texID uint32) []PageRef {
	return nil
}

// Evict 驱逐某纹理的若干页。
func (s *TextureStreamer) Evict(texID uint32, pages int) ([]PageRef, error) {
	return nil, errNotImplemented
}

// BeginSample 标记一张驻留页正在被采样。
func (s *TextureStreamer) BeginSample(ref PageRef) error {
	return errNotImplemented
}

// EndSample 结束一次采样。
func (s *TextureStreamer) EndSample(ref PageRef) error {
	return errNotImplemented
}

// Pending 返回某纹理等待中的页数。
func (s *TextureStreamer) Pending(texID uint32) int {
	return 0
}

// Stats 返回流式加载计数。
func (s *TextureStreamer) Stats() StreamStats {
	return StreamStats{}
}

// Snapshot 导出流式状态。
func (s *TextureStreamer) Snapshot() StreamSnapshot {
	return StreamSnapshot{}
}

// Restore 用快照整份替换流式状态。
func (s *TextureStreamer) Restore(snap StreamSnapshot) error {
	return errNotImplemented
}

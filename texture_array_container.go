package task

import (
	"errors"
	"sync"
)

// 未完成实现时统一返回的错误；补齐实现后所有导出方法都应改写为真实语义。
var errNotImplemented = errors.New("not implemented")

// 对外错误码，测试与题面引用同一批名字。
var (
	ErrInvalidCaps      = errors.New("invalid caps")
	ErrInvalidTexture   = errors.New("invalid texture")
	ErrInvalidInput     = errors.New("invalid input")
	ErrDuplicateTexture = errors.New("duplicate texture")
	ErrNoLayer          = errors.New("no layer available")
	ErrLayerFull        = errors.New("layer capacity exceeded")
	ErrInvalidLayer     = errors.New("invalid layer")
	ErrUnknownHandle    = errors.New("unknown handle")
	ErrNothingToCompact = errors.New("nothing to compact")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

// TextureDesc 是一张待装入数组层的纹理描述。
type TextureDesc struct {
	Name   string
	Width  int
	Height int
	Mips   int
}

// ContainerCaps 是层数、单层容量与对齐的配置。
type ContainerCaps struct {
	MaxLayers     int
	LayerCapacity int
	Alignment     int
}

// ArrayLayer 是装入结果，也是之后释放与查询用的句柄。
type ArrayLayer struct {
	Handle uint64
	Layer  int
	Offset int
	Span   int
}

// LayerInfo 是单层的使用情况。
type LayerInfo struct {
	Layer    int
	Used     int
	Capacity int
	Slots    int
}

// Move 是整理过程中的一次迁移。
type Move struct {
	Handle uint64
	From   int
	To     int
	Offset int
}

// SlotRecord 是快照里的单个槽位记录。
type SlotRecord struct {
	Handle uint64
	Name   string
	Layer  int
	Offset int
	Span   int
	Mips   int
}

// ContainerSnapshot 是整份可恢复的容器状态。
type ContainerSnapshot struct {
	Slots []SlotRecord
}

// ContainerStats 汇总容器操作计数。
type ContainerStats struct {
	Inserts     int
	Removes     int
	Compactions int
	Moves       int
	Failed      int
}

// TextureArrayContainer 把纹理按尺寸分级装入纹理数组容器。
type TextureArrayContainer struct {
	caps ContainerCaps
	mu   sync.RWMutex
}

// NewContainer 用给定容量建立容器。
func NewContainer(caps ContainerCaps) *TextureArrayContainer {
	return &TextureArrayContainer{caps: caps}
}

// Insert 装入一张纹理并返回所在层与偏移。
func (c *TextureArrayContainer) Insert(tex TextureDesc) (ArrayLayer, error) {
	return ArrayLayer{}, errNotImplemented
}

// Remove 释放一个已装入的槽位。
func (c *TextureArrayContainer) Remove(layer ArrayLayer) error {
	return errNotImplemented
}

// Reserve 在指定层尾部预留一段容量。
func (c *TextureArrayContainer) Reserve(layer int, texels int) error {
	return errNotImplemented
}

// Layers 返回各层使用情况，按层号升序。
func (c *TextureArrayContainer) Layers() []LayerInfo {
	return nil
}

// Compact 迁移槽位以释放整层空间。
func (c *TextureArrayContainer) Compact() ([]Move, error) {
	return nil, errNotImplemented
}

// Snapshot 导出全部槽位记录。
func (c *TextureArrayContainer) Snapshot() ContainerSnapshot {
	return ContainerSnapshot{}
}

// Restore 整份替换容器内容。
func (c *TextureArrayContainer) Restore(snap ContainerSnapshot) error {
	return errNotImplemented
}

// Find 按句柄查询槽位。
func (c *TextureArrayContainer) Find(handle uint64) (ArrayLayer, bool) {
	return ArrayLayer{}, false
}

// Usage 返回单层使用情况。
func (c *TextureArrayContainer) Usage(layer int) (LayerInfo, error) {
	return LayerInfo{}, errNotImplemented
}

// Stats 返回当前统计计数。
func (c *TextureArrayContainer) Stats() ContainerStats {
	return ContainerStats{}
}

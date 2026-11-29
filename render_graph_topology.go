package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPass     = errors.New("invalid pass")
	ErrDuplicate       = errors.New("duplicate pass")
	ErrUnknownPass     = errors.New("unknown pass")
	ErrTooManyRefs     = errors.New("too many resource refs")
	ErrPassLimit       = errors.New("pass limit exceeded")
	ErrVersionLimit    = errors.New("resource version limit exceeded")
	ErrInvalidResource = errors.New("invalid resource")
	ErrCycle           = errors.New("cycle detected")
	ErrUnknownResource = errors.New("unknown resource")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// ResourceRef 是通道对某一个资源的引用。
type ResourceRef struct {
	Name string
}

// GraphLimits 是渲染图的硬上限。
type GraphLimits struct {
	MaxPasses      int
	MaxRefsPerPass int
	MaxVersions    int
}

// PassVertex 是渲染图里的一个通道顶点。
type PassVertex struct {
	Name   string
	Reads  []string
	Writes []string
	Deps   []string
	Depth  int
}

// PassSpec 是可导出的通道声明。
type PassSpec struct {
	Name   string
	Reads  []string
	Writes []string
}

// GraphSnapshot 是可导出的图状态。
type GraphSnapshot struct {
	Passes   []PassSpec
	Versions map[string]int
	Order    []string
}

// RenderGraph 保存通道声明、资源版本与已发布的拓扑。
type RenderGraph struct {
	mu     sync.Mutex
	limits GraphLimits
}

// NewGraph 建立渲染图。
func NewGraph(limits GraphLimits) *RenderGraph {
	return &RenderGraph{limits: limits}
}

// AddPass 登记一个通道的资源读写声明。
func (g *RenderGraph) AddPass(name string, reads, writes []ResourceRef) error {
	return errNotImplemented
}

// RemovePass 删除一个通道。
func (g *RenderGraph) RemovePass(name string) error {
	return errNotImplemented
}

// Build 建边并返回全部顶点。
func (g *RenderGraph) Build() ([]PassVertex, error) {
	return nil, errNotImplemented
}

// Cull 裁剪没有消费者的纯写通道。
func (g *RenderGraph) Cull() ([]string, error) {
	return nil, errNotImplemented
}

// TopoOrder 返回确定性的拓扑序。
func (g *RenderGraph) TopoOrder() ([]string, error) {
	return nil, errNotImplemented
}

// Depends 返回某通道的直接前驱。
func (g *RenderGraph) Depends(name string) ([]string, error) {
	return nil, errNotImplemented
}

// Version 返回某个资源的当前写版本号。
func (g *RenderGraph) Version(resource string) (int, error) {
	return 0, errNotImplemented
}

// Passes 按登记顺序返回通道名。
func (g *RenderGraph) Passes() []string {
	return nil
}

// Snapshot 导出图状态。
func (g *RenderGraph) Snapshot() GraphSnapshot {
	return GraphSnapshot{}
}

// Restore 用快照整份替换图状态。
func (g *RenderGraph) Restore(s GraphSnapshot) error {
	return errNotImplemented
}

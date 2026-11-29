package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrNoListener     = errors.New("listener not configured")
	ErrBadListener    = errors.New("invalid listener")
	ErrBadSource      = errors.New("invalid source")
	ErrTooManySources = errors.New("too many sources")
	ErrBadModel       = errors.New("invalid rolloff model")
	ErrBadTick        = errors.New("invalid tick")
	ErrBadSmoothing   = errors.New("invalid smoothing limit")
	ErrBadSnapshot    = errors.New("invalid snapshot")
)

// Vec3 是三维世界坐标或方向。
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// RolloffKind 是距离衰减的分段方式。
type RolloffKind string

const (
	RolloffLinear  RolloffKind = "linear"
	RolloffInverse RolloffKind = "inverse"
)

// RolloffModel 描述单个声源的衰减区间与滚降方式。
type RolloffModel struct {
	Kind          RolloffKind
	MinDistance   float64
	MaxDistance   float64
	RolloffFactor float64
}

// SpatialGain 是单个声源在一拍里的增益与声像。
type SpatialGain struct {
	ID    string
	Gain  float64
	Pan   float64
	Left  float64
	Right float64
	Stale bool
}

// SpatialConfig 收敛声源数、单拍重算预算、平滑上限与下限增益。
type SpatialConfig struct {
	MaxSources       int
	MaxRecalcPerTick int
	SmoothingDelta   float64
	FloorGain        float64
}

// SourceState 是单个声源的可导出状态。
type SourceState struct {
	ID    string
	Pos   Vec3
	Model RolloffModel
	Gain  float64
	Pan   float64
	Left  float64
	Right float64
	Dirty bool
	Known bool
}

// SpatialSnapshot 是衰减器可导出的全部状态。
type SpatialSnapshot struct {
	ListenerPos     Vec3
	ListenerForward Vec3
	HasListener     bool
	Sources         []SourceState
	Smoothing       float64
	Stale           int
	LastTick        int
}

// Attenuation 按声源与听者的世界坐标计算增益与左右声像。
type Attenuation struct {
	mu sync.Mutex
}

// NewAttenuation 建立距离衰减与声像计算器。
func NewAttenuation(cfg SpatialConfig) *Attenuation {
	return &Attenuation{}
}

// SetListener 设置听者位置与朝向，并把全部声源标记为待重算。
func (a *Attenuation) SetListener(pos, forward Vec3) error {
	return errNotImplemented
}

// UpsertSource 插入或更新一个声源。
func (a *Attenuation) UpsertSource(id string, pos Vec3, model RolloffModel) error {
	return errNotImplemented
}

// RemoveSource 移除一个声源，未知标识按幂等成功处理。
func (a *Attenuation) RemoveSource(id string) error {
	return errNotImplemented
}

// Mix 按 tick 计算这一拍的全部声源增益。
func (a *Attenuation) Mix(tick int) ([]SpatialGain, error) {
	return nil, errNotImplemented
}

// SetSmoothing 设置每拍增益变化量上限，零表示不限制。
func (a *Attenuation) SetSmoothing(maxDelta float64) error {
	return errNotImplemented
}

// SourceCount 返回当前声源数量。
func (a *Attenuation) SourceCount() int {
	return 0
}

// StaleCount 返回累计沿用缓存的声源次数。
func (a *Attenuation) StaleCount() int {
	return 0
}

// Sources 返回按标识升序的声源列表。
func (a *Attenuation) Sources() []string {
	return nil
}

// Gain 返回某个声源最近一拍的增益结果。
func (a *Attenuation) Gain(id string) (SpatialGain, bool) {
	return SpatialGain{}, false
}

// Snapshot 导出衰减器状态。
func (a *Attenuation) Snapshot() SpatialSnapshot {
	return SpatialSnapshot{}
}

// Restore 用导出状态整体替换当前状态。
func (a *Attenuation) Restore(s SpatialSnapshot) error {
	return errNotImplemented
}

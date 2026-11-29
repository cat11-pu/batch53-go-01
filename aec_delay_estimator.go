package task

import (
	"errors"
	"math"
	"sync"
)

var (
	ErrEmptyBlock  = errors.New("empty audio block")
	ErrBadConfig   = errors.New("invalid aec configuration")
	ErrBadSnapshot = errors.New("inconsistent aec snapshot")
)

// AecConfig 配置参考缓冲容量、互相关搜索窗与延迟修正策略。
type AecConfig struct {
	BufferCapacity  int
	SearchWindow    int
	DriftThreshold  int
	DriftStep       int
	MaxCorrection   int
	ConfidenceFloor float64
}

// AecSnapshot 是参考缓冲与延迟估计的可恢复状态。
type AecSnapshot struct {
	Delay      int
	Confidence float64
	WrapCount  uint64
	Frozen     bool
	DoubleTalk bool
	Pending    int
	Reference  []int16
}

// EchoTap 维护参考信号环形窗口并把参考与采集对齐。
type EchoTap struct {
	cfg AecConfig

	mu sync.RWMutex

	reference []int16
	refHead   int
	refSize   int
	wraps     uint64
	refTotal  int64

	capture      []int16
	captureHead  int
	captureSize  int
	captureTotal int64

	delay      int
	confidence float64

	frozen           bool
	doubleTalk       bool
	frozenTarget     int
	frozenConfidence float64
}

// NewEchoTap 按给定配置建立参考缓冲。
func NewEchoTap(cfg AecConfig) *EchoTap {
	e := &EchoTap{
		cfg:          cfg,
		delay:        -1,
		frozenTarget: -1,
	}
	if cfg.BufferCapacity > 0 {
		e.reference = make([]int16, cfg.BufferCapacity)
	}
	historyCapacity := cfg.BufferCapacity
	if minimum := cfg.SearchWindow + 2; historyCapacity < minimum {
		historyCapacity = minimum
	}
	if historyCapacity > 0 {
		e.capture = make([]int16, historyCapacity)
	}
	return e
}

// PushReference 追加一段参考信号。
func (e *EchoTap) PushReference(pcm []int16) error {
	if len(pcm) == 0 {
		return ErrEmptyBlock
	}
	if !validConfig(e.cfg) {
		return ErrBadConfig
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	for _, sample := range pcm {
		if e.refSize < len(e.reference) {
			e.reference[(e.refHead+e.refSize)%len(e.reference)] = sample
			e.refSize++
		} else {
			e.reference[e.refHead] = sample
			e.refHead = (e.refHead + 1) % len(e.reference)
			e.wraps++
		}
	}
	e.refTotal += int64(len(pcm))
	return nil
}

// PushCapture 追加一段采集信号并返回对齐后的残差。
func (e *EchoTap) PushCapture(pcm []int16) ([]int16, error) {
	if len(pcm) == 0 {
		return nil, ErrEmptyBlock
	}
	if !validConfig(e.cfg) {
		return nil, ErrBadConfig
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	captureStart := e.captureTotal
	e.appendCaptureLocked(pcm)
	e.captureTotal += int64(len(pcm))

	if len(e.reference) == 0 || e.refSize == 0 {
		e.delay = -1
		e.confidence = 0
		return append([]int16(nil), pcm...), nil
	}

	ref := e.referenceCopyLocked()
	analysisCapture, analysisStart := e.captureAnalysisLocked(pcm, captureStart)
	analysisBases := e.alignmentBasesLocked(analysisStart, len(analysisCapture))
	blockBases := e.alignmentBasesLocked(captureStart, len(pcm))

	var estimateBase int64
	var estimateCaptureLen int
	haveAlignment := false
	if !e.doubleTalk && len(analysisCapture) >= e.cfg.SearchWindow {
		target, confidence, base, ok := bestDelay(ref, analysisCapture, analysisBases, e.cfg.SearchWindow, e.delay)
		if ok {
			estimateBase = base
			estimateCaptureLen = len(analysisCapture)
			haveAlignment = true
			if e.frozen {
				if confidence >= e.cfg.ConfidenceFloor {
					e.frozenTarget = target
					e.frozenConfidence = confidence
				}
			} else {
				e.advanceEstimateLocked(target, confidence)
			}
		}
	}

	residual := append([]int16(nil), pcm...)
	if e.doubleTalk || e.delay < 0 {
		return residual, nil
	}

	base := bestBaseForDelay(ref, pcm, blockBases, e.delay)
	if haveAlignment {
		alignedBlockBase := estimateBase + int64(estimateCaptureLen-len(pcm))
		base = alignedBlockBase
	}
	for i := range residual {
		refIndex := base + int64(i) - int64(e.delay)
		if refIndex < 0 || refIndex >= int64(len(ref)) {
			continue
		}
		value := int32(pcm[i]) - int32(ref[refIndex])
		if value > math.MaxInt16 {
			value = math.MaxInt16
		} else if value < math.MinInt16 {
			value = math.MinInt16
		}
		residual[i] = int16(value)
	}
	return residual, nil
}

// EstimateDelay 返回当前估计的参考-采集延迟与置信度。
func (e *EchoTap) EstimateDelay() (int, float64) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.delay, e.confidence
}

// SetDoubleTalk 标记当前是否处于双讲状态。双讲优先旁路残差并暂停估计，
// 但不会修改显式冻结状态。
func (e *EchoTap) SetDoubleTalk(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.doubleTalk = on
}

// Freeze 冻结自适应，保留当前延迟估计。
func (e *EchoTap) Freeze() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.frozen {
		e.frozen = true
		e.frozenTarget = -1
		e.frozenConfidence = 0
	}
	return nil
}

// Unfreeze 解除冻结，并把冻结期累计的漂移受限地一次性应用。
func (e *EchoTap) Unfreeze() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.frozen {
		return nil
	}

	e.frozen = false
	target := e.frozenTarget
	confidence := e.frozenConfidence
	e.frozenTarget = -1
	e.frozenConfidence = 0

	if target < 0 || confidence < e.cfg.ConfidenceFloor {
		return nil
	}
	if e.delay < 0 {
		e.delay = target
		e.confidence = confidence
		return nil
	}

	diff := target - e.delay
	if absInt(diff) <= e.cfg.DriftThreshold {
		return nil
	}
	correction := e.cfg.MaxCorrection
	if correction > absInt(diff) {
		correction = absInt(diff)
	}
	if diff > 0 {
		e.delay += correction
	} else {
		e.delay -= correction
	}
	e.confidence = confidence
	return nil
}

// Capacity 返回参考缓冲的样本容量。
func (e *EchoTap) Capacity() int {
	return e.cfg.BufferCapacity
}

// WrapCount 返回参考缓冲累计被覆盖的样本数。
func (e *EchoTap) WrapCount() uint64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.wraps
}

// Pending 返回参考缓冲中尚未被覆盖的有效样本数。
func (e *EchoTap) Pending() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.refSize
}

// Snapshot 导出一份可恢复的延迟估计状态。
func (e *EchoTap) Snapshot() AecSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return AecSnapshot{
		Delay:      e.delay,
		Confidence: e.confidence,
		WrapCount:  e.wraps,
		Frozen:     e.frozen,
		DoubleTalk: e.doubleTalk,
		Pending:    e.refSize,
		Reference:  e.referenceCopyLocked(),
	}
}

// Restore 用快照整体替换当前状态。
func (e *EchoTap) Restore(s AecSnapshot) error {
	if s.Delay < -1 ||
		math.IsNaN(s.Confidence) ||
		math.IsInf(s.Confidence, 0) ||
		s.Confidence < 0 ||
		s.Confidence > 1 ||
		s.Pending < 0 ||
		s.Pending > e.cfg.BufferCapacity ||
		len(s.Reference) != s.Pending {
		return ErrBadSnapshot
	}
	if !validConfig(e.cfg) {
		return ErrBadConfig
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.reference = make([]int16, e.cfg.BufferCapacity)
	copy(e.reference, s.Reference)
	e.refHead = 0
	e.refSize = s.Pending
	e.wraps = s.WrapCount
	e.refTotal = int64(s.WrapCount) + int64(s.Pending)
	e.captureHead = 0
	e.captureSize = 0
	e.captureTotal = e.refTotal

	e.delay = s.Delay
	e.confidence = s.Confidence
	e.frozen = s.Frozen
	e.doubleTalk = s.DoubleTalk
	e.frozenTarget = -1
	e.frozenConfidence = 0
	return nil
}

func validConfig(cfg AecConfig) bool {
	return cfg.BufferCapacity > 0 &&
		cfg.SearchWindow > 0 &&
		cfg.DriftThreshold >= 0 &&
		cfg.DriftStep >= 0 &&
		cfg.MaxCorrection >= 0 &&
		!math.IsNaN(cfg.ConfidenceFloor) &&
		!math.IsInf(cfg.ConfidenceFloor, 0) &&
		cfg.ConfidenceFloor >= 0 &&
		cfg.ConfidenceFloor <= 1
}

func (e *EchoTap) referenceCopyLocked() []int16 {
	if e.refSize == 0 {
		return nil
	}
	out := make([]int16, e.refSize)
	first := len(e.reference) - e.refHead
	if first > e.refSize {
		first = e.refSize
	}
	copy(out, e.reference[e.refHead:e.refHead+first])
	copy(out[first:], e.reference[:e.refSize-first])
	return out
}

func (e *EchoTap) appendCaptureLocked(pcm []int16) {
	if len(e.capture) == 0 {
		return
	}
	for _, sample := range pcm {
		if e.captureSize < len(e.capture) {
			e.capture[(e.captureHead+e.captureSize)%len(e.capture)] = sample
			e.captureSize++
		} else {
			e.capture[e.captureHead] = sample
			e.captureHead = (e.captureHead + 1) % len(e.capture)
		}
	}
}

func (e *EchoTap) captureHistoryCopyLocked() []int16 {
	if e.captureSize == 0 {
		return nil
	}
	out := make([]int16, e.captureSize)
	first := len(e.capture) - e.captureHead
	if first > e.captureSize {
		first = e.captureSize
	}
	copy(out, e.capture[e.captureHead:e.captureHead+first])
	copy(out[first:], e.capture[:e.captureSize-first])
	return out
}

func (e *EchoTap) captureAnalysisLocked(block []int16, blockStart int64) ([]int16, int64) {
	if len(block) >= e.cfg.SearchWindow {
		return block, blockStart
	}
	history := e.captureHistoryCopyLocked()
	limit := e.cfg.SearchWindow + 2
	if len(history) > limit {
		history = history[len(history)-limit:]
	}
	return history, e.captureTotal - int64(len(history))
}

func (e *EchoTap) alignmentBasesLocked(captureStart int64, blockLen int) []int64 {
	tailBase := int64(e.refSize - blockLen)
	refStart := e.refTotal - int64(e.refSize)
	streamBase := captureStart - refStart
	if tailBase == streamBase {
		return []int64{tailBase}
	}
	return []int64{tailBase, streamBase}
}

// advanceEstimateLocked 整帧丢弃低于置信度门限的测量，因此 EstimateDelay
// 上报的置信度始终对应最后一次被接受的延迟估计。
func (e *EchoTap) advanceEstimateLocked(target int, confidence float64) {
	if confidence < e.cfg.ConfidenceFloor {
		return
	}
	if e.delay < 0 {
		e.delay = target
		e.confidence = confidence
		return
	}

	diff := target - e.delay
	if absInt(diff) > e.cfg.DriftThreshold {
		step := e.cfg.DriftStep
		if step > e.cfg.MaxCorrection {
			step = e.cfg.MaxCorrection
		}
		if step > absInt(diff) {
			step = absInt(diff)
		}
		if diff > 0 {
			e.delay += step
		} else {
			e.delay -= step
		}
	}
	e.confidence = confidence
}

func bestDelay(ref, capture []int16, bases []int64, searchWindow, preferredDelay int) (int, float64, int64, bool) {
	bestScore := -1.0
	bestLag := 0
	bestOverlap := 0
	bestDistance := 0
	bestBase := bases[0]
	found := false

	for lag := 0; lag <= searchWindow; lag++ {
		for _, base := range bases {
			score, overlap := normalizedCorrelation(ref, capture, base, lag)
			if overlap < 2 {
				continue
			}
			found = true
			distance := 0
			if preferredDelay >= 0 {
				distance = absInt(lag - preferredDelay)
			}
			if score > bestScore+1e-12 ||
				(math.Abs(score-bestScore) <= 1e-12 &&
					(overlap > bestOverlap ||
						(overlap == bestOverlap && distance < bestDistance))) {
				bestScore = score
				bestLag = lag
				bestOverlap = overlap
				bestDistance = distance
				bestBase = base
			}
		}
	}
	return bestLag, clampConfidence(bestScore), bestBase, found
}

func bestBaseForDelay(ref, capture []int16, bases []int64, delay int) int64 {
	bestBase := bases[0]
	bestScore := -1.0
	bestOverlap := 0

	for _, base := range bases {
		score, overlap := normalizedCorrelation(ref, capture, base, delay)
		if overlap > 0 && (score > bestScore+1e-12 ||
			(math.Abs(score-bestScore) <= 1e-12 && overlap > bestOverlap)) {
			bestBase = base
			bestScore = score
			bestOverlap = overlap
		}
	}
	return bestBase
}

func normalizedCorrelation(ref, capture []int16, base int64, lag int) (float64, int) {
	var count int
	var sumCapture, sumReference float64
	var sumCapture2, sumReference2, sumProduct float64

	for i, captureSample := range capture {
		refIndex := base + int64(i) - int64(lag)
		if refIndex < 0 || refIndex >= int64(len(ref)) {
			continue
		}
		x := float64(captureSample)
		y := float64(ref[refIndex])
		count++
		sumCapture += x
		sumReference += y
		sumCapture2 += x * x
		sumReference2 += y * y
		sumProduct += x * y
	}
	if count < 2 {
		return 0, count
	}

	n := float64(count)
	covariance := sumProduct - sumCapture*sumReference/n
	varianceCapture := sumCapture2 - sumCapture*sumCapture/n
	varianceReference := sumReference2 - sumReference*sumReference/n
	if varianceCapture <= 0 || varianceReference <= 0 {
		return 0, count
	}

	score := covariance / math.Sqrt(varianceCapture*varianceReference)
	if math.IsNaN(score) || math.IsInf(score, 0) {
		return 0, count
	}
	return math.Abs(score), count
}

func clampConfidence(confidence float64) float64 {
	if math.IsNaN(confidence) || confidence < 0 {
		return 0
	}
	if confidence > 1 {
		return 1
	}
	return confidence
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

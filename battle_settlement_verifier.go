package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrEventBudget     = errors.New("event budget exceeded")
	ErrDuplicateEvent  = errors.New("duplicate event seq")
	ErrEventGap        = errors.New("event stream incomplete")
	ErrMatchUnknown    = errors.New("match unknown")
	ErrQuarantined     = errors.New("match quarantined")
	ErrPendingEvents   = errors.New("event stream pending")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// MatchID 是对局编号。
type MatchID string

// Digest 是事件流摘要的十六进制文本。
type Digest string

// BattleEvent 是一条战斗事件。
type BattleEvent struct {
	Seq   int
	Kind  string
	Actor string
	Value int
	At    int64
}

// Drop 是一组掉落。
type Drop struct {
	Item string
	Qty  int
}

// BattleResult 是客户端上报的一次战斗结果。
type BattleResult struct {
	MatchID      MatchID
	Events       []BattleEvent
	ClientDigest Digest
	EndedAt      int64
	Duration     int64
}

// VerdictStatus 是校验结论。
type VerdictStatus string

const (
	VerdictVerified    VerdictStatus = "verified"
	VerdictMismatch    VerdictStatus = "mismatch"
	VerdictPending     VerdictStatus = "pending"
	VerdictQuarantined VerdictStatus = "quarantined"
)

// Verdict 是一次校验的结论。
type Verdict struct {
	MatchID      MatchID
	Status       VerdictStatus
	ServerDigest Digest
	ClientDigest Digest
	Reasons      []string
}

// Settlement 是一次战斗结算。
type Settlement struct {
	MatchID   MatchID
	Damage    int
	Drops     []Drop
	Duration  int64
	Amount    int
	RewardKey string
	At        int64
	Released  bool
}

// VerifyConfig 给出重算与奖励参数。
type VerifyConfig struct {
	MaxEvents      int
	WaitLimitMs    int64
	PricePerDamage int
	MaxReward      int
}

// VerifierState 是校验器的完整状态快照。
type VerifierState struct {
	Results     []BattleResult
	Verdicts    []Verdict
	Settlements []Settlement
	Quarantined []MatchID
	Released    []MatchID
}

// SettlementProof 负责结算重算、摘要比对与落账。
type SettlementProof struct {
	cfg VerifyConfig
	mu  sync.Mutex

	results      map[MatchID]BattleResult
	verdicts     map[MatchID]Verdict
	settlements  map[MatchID]Settlement
	quarantined  map[MatchID]string
	released     map[MatchID]bool
	pendingSince map[MatchID]time.Time
	rewardKeys   map[string]MatchID
}

// NewSettlementVerifier 用给定配置构造校验器。
func NewSettlementVerifier(cfg VerifyConfig) *SettlementProof {
	v := &SettlementProof{cfg: cfg}
	v.initLocked()
	return v
}

func (v *SettlementProof) initLocked() {
	if v.results == nil {
		v.results = make(map[MatchID]BattleResult)
	}
	if v.verdicts == nil {
		v.verdicts = make(map[MatchID]Verdict)
	}
	if v.settlements == nil {
		v.settlements = make(map[MatchID]Settlement)
	}
	if v.quarantined == nil {
		v.quarantined = make(map[MatchID]string)
	}
	if v.released == nil {
		v.released = make(map[MatchID]bool)
	}
	if v.pendingSince == nil {
		v.pendingSince = make(map[MatchID]time.Time)
	}
	if v.rewardKeys == nil {
		v.rewardKeys = make(map[string]MatchID)
	}
}

// Submit 校验客户端上报结果并给出结论。
func (v *SettlementProof) Submit(result BattleResult) (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if existing, ok := v.verdicts[result.MatchID]; ok {
		switch existing.Status {
		case VerdictVerified, VerdictQuarantined:
			return cloneVerdict(existing), nil
		case VerdictPending:
			if v.pendingExpiredLocked(result.MatchID, time.Now()) {
				return cloneVerdict(existing), nil
			}
		}
	}

	digest, gap, err := computeDigest(v.cfg, result)
	if err != nil {
		return Verdict{}, err
	}

	if gap {
		now := time.Now()
		since, ok := v.pendingSince[result.MatchID]
		if !ok {
			since = now
			v.pendingSince[result.MatchID] = since
		}
		verdict := Verdict{
			MatchID:      result.MatchID,
			Status:       VerdictPending,
			ServerDigest: digest,
			ClientDigest: result.ClientDigest,
			Reasons:      pendingReasons(firstMissing(result.Events), since),
		}
		v.results[result.MatchID] = cloneResult(result)
		v.verdicts[result.MatchID] = verdict
		return cloneVerdict(verdict), nil
	}

	verdict := v.Compare(result.ClientDigest, digest)
	verdict.MatchID = result.MatchID
	if verdict.Status == VerdictMismatch {
		verdict.Status = VerdictQuarantined
	}
	v.results[result.MatchID] = cloneResult(result)
	v.verdicts[result.MatchID] = verdict
	delete(v.pendingSince, result.MatchID)

	if verdict.Status == VerdictQuarantined {
		if _, exists := v.quarantined[result.MatchID]; !exists {
			v.quarantined[result.MatchID] = firstReason(verdict.Reasons)
		}
	}
	return cloneVerdict(verdict), nil
}

// Recompute 按事件流重算服务端摘要。
func (v *SettlementProof) Recompute(result BattleResult) (Digest, error) {
	digest, gap, err := computeDigest(v.cfg, result)
	if err != nil {
		return "", err
	}
	if gap {
		return digest, ErrEventGap
	}
	return digest, nil
}

// Compare 比对两份摘要。
func (v *SettlementProof) Compare(clientDigest, serverDigest Digest) Verdict {
	if clientDigest == serverDigest {
		return Verdict{
			Status:       VerdictVerified,
			ServerDigest: serverDigest,
			ClientDigest: clientDigest,
		}
	}
	return Verdict{
		Status:       VerdictMismatch,
		ServerDigest: serverDigest,
		ClientDigest: clientDigest,
		Reasons: []string{
			fmt.Sprintf("digest mismatch: client=%s server=%s", clientDigest, serverDigest),
		},
	}
}

// Settle 落账并返回结算结果。
func (v *SettlementProof) Settle(matchID MatchID) (Settlement, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if settlement, ok := v.settlements[matchID]; ok {
		return cloneSettlement(settlement), nil
	}

	result, hasResult := v.results[matchID]
	verdict, hasVerdict := v.verdicts[matchID]
	if !hasResult {
		return Settlement{}, ErrMatchUnknown
	}

	if _, held := v.quarantined[matchID]; held && !v.released[matchID] {
		return Settlement{}, ErrQuarantined
	}

	if hasVerdict {
		switch verdict.Status {
		case VerdictPending:
			if !v.pendingExpiredLocked(matchID, time.Now()) {
				return Settlement{}, ErrPendingEvents
			}
			return v.storeSettlementLocked(matchID, result, verdict, true)
		case VerdictQuarantined:
			if !v.released[matchID] {
				return Settlement{}, ErrQuarantined
			}
		case VerdictMismatch:
			if !v.released[matchID] {
				return Settlement{}, ErrQuarantined
			}
		case VerdictVerified:
		default:
			return Settlement{}, ErrQuarantined
		}
	} else {
		return Settlement{}, ErrMatchUnknown
	}

	return v.storeSettlementLocked(matchID, result, verdict, false)
}

func (v *SettlementProof) storeSettlementLocked(matchID MatchID, result BattleResult, verdict Verdict, forfeit bool) (Settlement, error) {
	var damage int
	var drops []Drop
	if !forfeit {
		damage, drops = aggregateRewards(result.Events)
	}

	amount := damage * v.cfg.PricePerDamage
	if amount > v.cfg.MaxReward {
		amount = v.cfg.MaxReward
	}

	rewardKey := string(matchID) + ":" + string(verdict.ServerDigest)
	if owner, exists := v.rewardKeys[rewardKey]; exists && owner != matchID {
		for _, existing := range v.settlements {
			if existing.RewardKey == rewardKey {
				return cloneSettlement(existing), nil
			}
		}
	}

	settlement := Settlement{
		MatchID:   matchID,
		Damage:    damage,
		Drops:     drops,
		Duration:  result.Duration,
		Amount:    amount,
		RewardKey: rewardKey,
		At:        result.EndedAt,
		Released:  v.released[matchID],
	}
	v.settlements[matchID] = cloneSettlement(settlement)
	v.rewardKeys[rewardKey] = matchID
	return cloneSettlement(settlement), nil
}

// Quarantine 把对局放进隔离队列。
func (v *SettlementProof) Quarantine(matchID MatchID, reason string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if strings.TrimSpace(reason) == "" {
		return ErrInvalidInput
	}
	if !v.knownLocked(matchID) {
		return ErrMatchUnknown
	}
	if _, settled := v.settlements[matchID]; settled {
		return nil
	}
	if _, exists := v.quarantined[matchID]; !exists {
		v.quarantined[matchID] = reason
	}
	delete(v.released, matchID)
	return nil
}

// Replay 重新给出已存结果的校验结论。
func (v *SettlementProof) Replay(matchID MatchID) (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if verdict, ok := v.verdicts[matchID]; ok {
		return cloneVerdict(verdict), nil
	}
	if !v.knownLocked(matchID) {
		return Verdict{}, ErrMatchUnknown
	}
	return Verdict{}, ErrMatchUnknown
}

// Release 放行被隔离的对局。
func (v *SettlementProof) Release(matchID MatchID) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if !v.knownLocked(matchID) {
		return ErrMatchUnknown
	}
	delete(v.quarantined, matchID)
	v.released[matchID] = true
	return nil
}

// Pending 列出仍在等待补事件的对局。
func (v *SettlementProof) Pending() []MatchID {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	now := time.Now()
	pending := make([]MatchID, 0)
	for matchID, verdict := range v.verdicts {
		if verdict.Status != VerdictPending {
			continue
		}
		if _, settled := v.settlements[matchID]; settled {
			continue
		}
		if _, held := v.quarantined[matchID]; held {
			continue
		}
		if v.pendingExpiredLocked(matchID, now) {
			continue
		}
		pending = append(pending, matchID)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i] < pending[j] })
	return pending
}

// Snapshot 导出当前状态快照。
func (v *SettlementProof) Snapshot() VerifierState {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	state := VerifierState{
		Results:     make([]BattleResult, 0, len(v.results)),
		Verdicts:    make([]Verdict, 0, len(v.verdicts)),
		Settlements: make([]Settlement, 0, len(v.settlements)),
		Quarantined: make([]MatchID, 0, len(v.quarantined)),
		Released:    make([]MatchID, 0, len(v.released)),
	}

	for _, matchID := range sortedResultIDs(v.results) {
		state.Results = append(state.Results, cloneResult(v.results[matchID]))
	}
	for _, matchID := range sortedVerdictIDs(v.verdicts) {
		state.Verdicts = append(state.Verdicts, cloneVerdict(v.verdicts[matchID]))
	}
	for _, matchID := range sortedSettlementIDs(v.settlements) {
		state.Settlements = append(state.Settlements, cloneSettlement(v.settlements[matchID]))
	}
	for matchID := range v.quarantined {
		state.Quarantined = append(state.Quarantined, matchID)
	}
	for matchID := range v.released {
		state.Released = append(state.Released, matchID)
	}
	sort.Slice(state.Quarantined, func(i, j int) bool { return state.Quarantined[i] < state.Quarantined[j] })
	sort.Slice(state.Released, func(i, j int) bool { return state.Released[i] < state.Released[j] })
	return state
}

// Restore 用快照整体替换当前状态。
func (v *SettlementProof) Restore(s VerifierState) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initLocked()

	if len(s.Results) == 0 && len(s.Verdicts) == 0 && len(s.Settlements) == 0 &&
		len(s.Quarantined) == 0 && len(s.Released) == 0 {
		return ErrInvalidSnapshot
	}

	results := make(map[MatchID]BattleResult, len(s.Results))
	for _, result := range s.Results {
		if result.MatchID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := results[result.MatchID]; exists {
			return ErrInvalidSnapshot
		}
		results[result.MatchID] = cloneResult(result)
	}

	verdicts := make(map[MatchID]Verdict, len(s.Verdicts))
	for _, verdict := range s.Verdicts {
		if verdict.MatchID == "" || !validVerdictStatus(verdict.Status) {
			return ErrInvalidSnapshot
		}
		if _, exists := verdicts[verdict.MatchID]; exists {
			return ErrInvalidSnapshot
		}
		verdicts[verdict.MatchID] = cloneVerdict(verdict)
	}

	settlements := make(map[MatchID]Settlement, len(s.Settlements))
	rewardKeys := make(map[string]MatchID, len(s.Settlements))
	for _, settlement := range s.Settlements {
		if settlement.MatchID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := settlements[settlement.MatchID]; exists {
			return ErrInvalidSnapshot
		}
		owned, exists := rewardKeys[settlement.RewardKey]
		if exists && owned != settlement.MatchID {
			return ErrInvalidSnapshot
		}
		settlements[settlement.MatchID] = cloneSettlement(settlement)
		rewardKeys[settlement.RewardKey] = settlement.MatchID
	}

	quarantined := make(map[MatchID]string, len(s.Quarantined))
	for _, matchID := range s.Quarantined {
		if matchID == "" {
			return ErrInvalidSnapshot
		}
		quarantined[matchID] = "restored quarantine"
	}
	released := make(map[MatchID]bool, len(s.Released))
	for _, matchID := range s.Released {
		if matchID == "" {
			return ErrInvalidSnapshot
		}
		released[matchID] = true
	}

	pendingSince := make(map[MatchID]time.Time)
	now := time.Now()
	for matchID, verdict := range verdicts {
		if verdict.Status == VerdictPending {
			if _, settled := settlements[matchID]; !settled {
				if since, ok := parsePendingSince(verdict.Reasons); ok {
					pendingSince[matchID] = since
				} else {
					pendingSince[matchID] = now
				}
			}
		}
	}

	v.results = results
	v.verdicts = verdicts
	v.settlements = settlements
	v.quarantined = quarantined
	v.released = released
	v.pendingSince = pendingSince
	v.rewardKeys = rewardKeys
	return nil
}

func (v *SettlementProof) pendingExpiredLocked(matchID MatchID, now time.Time) bool {
	if v.cfg.WaitLimitMs <= 0 {
		return false
	}
	since, ok := v.pendingSince[matchID]
	if !ok {
		return false
	}
	limit := time.Duration(v.cfg.WaitLimitMs) * time.Millisecond
	return now.Sub(since) > limit
}

func (v *SettlementProof) knownLocked(matchID MatchID) bool {
	if _, ok := v.results[matchID]; ok {
		return true
	}
	if _, ok := v.verdicts[matchID]; ok {
		return true
	}
	if _, ok := v.settlements[matchID]; ok {
		return true
	}
	if _, ok := v.quarantined[matchID]; ok {
		return true
	}
	if _, ok := v.released[matchID]; ok {
		return true
	}
	return false
}

func computeDigest(cfg VerifyConfig, result BattleResult) (Digest, bool, error) {
	if result.MatchID == "" || len(result.Events) == 0 {
		return "", false, ErrInvalidInput
	}
	for _, event := range result.Events {
		if event.Seq <= 0 {
			return "", false, ErrInvalidInput
		}
	}
	if len(result.Events) > cfg.MaxEvents {
		return "", false, ErrEventBudget
	}

	seen := make(map[int]struct{}, len(result.Events))
	for _, event := range result.Events {
		if _, exists := seen[event.Seq]; exists {
			return "", false, ErrDuplicateEvent
		}
		seen[event.Seq] = struct{}{}
	}

	sorted := append([]BattleEvent(nil), result.Events...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })

	var builder strings.Builder
	for index, event := range sorted {
		if index > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(strconv.Itoa(event.Seq))
		builder.WriteByte('|')
		builder.WriteString(event.Kind)
		builder.WriteByte('|')
		builder.WriteString(event.Actor)
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(event.Value))
		builder.WriteByte('|')
		builder.WriteString(strconv.FormatInt(event.At, 10))
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return Digest(hex.EncodeToString(sum[:])), eventGap(sorted), nil
}

func eventGap(sorted []BattleEvent) bool {
	expected := 1
	for _, event := range sorted {
		if event.Seq != expected {
			return true
		}
		expected++
	}
	return false
}

func firstMissing(events []BattleEvent) int {
	sorted := append([]BattleEvent(nil), events...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Seq < sorted[j].Seq })
	expected := 1
	for _, event := range sorted {
		if event.Seq != expected {
			return expected
		}
		expected++
	}
	return expected
}

func aggregateRewards(events []BattleEvent) (int, []Drop) {
	damage := 0
	dropsByItem := make(map[string]int)
	for _, event := range events {
		switch event.Kind {
		case "damage":
			damage += event.Value
		case "drop":
			dropsByItem[event.Actor] += event.Value
		}
	}

	items := make([]string, 0, len(dropsByItem))
	for item := range dropsByItem {
		items = append(items, item)
	}
	sort.Strings(items)
	drops := make([]Drop, 0, len(items))
	for _, item := range items {
		drops = append(drops, Drop{Item: item, Qty: dropsByItem[item]})
	}
	return damage, drops
}

func validVerdictStatus(status VerdictStatus) bool {
	switch status {
	case VerdictVerified, VerdictMismatch, VerdictPending, VerdictQuarantined:
		return true
	default:
		return false
	}
}

func firstReason(reasons []string) string {
	if len(reasons) == 0 {
		return "digest mismatch"
	}
	return reasons[0]
}

const pendingSincePrefix = "pending since "

func pendingReasons(missing int, since time.Time) []string {
	return []string{
		fmt.Sprintf("event stream missing sequence %d", missing),
		pendingSincePrefix + since.UTC().Format(time.RFC3339Nano),
	}
}

func parsePendingSince(reasons []string) (time.Time, bool) {
	for _, reason := range reasons {
		if !strings.HasPrefix(reason, pendingSincePrefix) {
			continue
		}
		since, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(reason, pendingSincePrefix))
		if err == nil {
			return since, true
		}
	}
	return time.Time{}, false
}

func cloneResult(result BattleResult) BattleResult {
	cloned := result
	cloned.Events = append([]BattleEvent(nil), result.Events...)
	return cloned
}

func cloneVerdict(verdict Verdict) Verdict {
	cloned := verdict
	cloned.Reasons = append([]string(nil), verdict.Reasons...)
	return cloned
}

func cloneSettlement(settlement Settlement) Settlement {
	cloned := settlement
	cloned.Drops = append([]Drop(nil), settlement.Drops...)
	return cloned
}

func sortedResultIDs(results map[MatchID]BattleResult) []MatchID {
	ids := make([]MatchID, 0, len(results))
	for matchID := range results {
		ids = append(ids, matchID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedVerdictIDs(verdicts map[MatchID]Verdict) []MatchID {
	ids := make([]MatchID, 0, len(verdicts))
	for matchID := range verdicts {
		ids = append(ids, matchID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedSettlementIDs(settlements map[MatchID]Settlement) []MatchID {
	ids := make([]MatchID, 0, len(settlements))
	for matchID := range settlements {
		ids = append(ids, matchID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Package task rolls loot from weighted drop tables with a deterministic
// random stream, exclusive groups and idempotent batch replay.
package task

import (
	"errors"
	"math/big"
	"math/rand"
	"sort"
	"sync"
)

// Errors reported by the drop roller.
var (
	ErrBadTable       = errors.New("drop table is invalid")
	ErrUnknownTable   = errors.New("unknown drop table")
	ErrBadRequest     = errors.New("roll request is invalid")
	ErrRollIDConflict = errors.New("roll id is bound to another request")
	ErrBatchTooLarge  = errors.New("roll batch exceeds the limit")
	ErrVerifyFailed   = errors.New("roll result does not match its trace")
	ErrUnknownRoll    = errors.New("unknown roll id")
)

// MaxBatchSize is the hard limit on one RollBatch call and on one request's
// item count.
const MaxBatchSize = 64

// ScopeAll addresses every scope in Reset.
const ScopeAll ScopeID = "*"

// maxGroupWeight is the fixed-point range used when a group's raw weights do
// not fit in a signed 32-bit integer.
const maxGroupWeight uint64 = 1<<31 - 1

// GroupID identifies one mutually exclusive drop group.
type GroupID string

// RollID identifies one loot roll.
type RollID string

// ScopeID groups rolls for resets, for example one encounter.
type ScopeID string

// ItemID identifies one droppable item.
type ItemID string

// DropEntry is one weighted row of a drop table.
type DropEntry struct {
	Item   ItemID
	Weight int64
	Group  GroupID
}

// DropTable is one named loot table.
type DropTable struct {
	ID      string
	Entries []DropEntry
}

// RollRequest asks for Count items from one table.
type RollRequest struct {
	RollID  RollID
	TableID string
	Scope   ScopeID
	Count   int
}

// RollResult is the rolled outcome of one request.
type RollResult struct {
	RollID  RollID
	TableID string
	Scope   ScopeID
	Items   []ItemID
	Seq     uint64
}

// RollTrace explains how one roll was produced.
type RollTrace struct {
	RollID        RollID
	Seq           uint64
	Items         []ItemID
	SkippedGroups []GroupID
	Rolled        bool
}

type compiledEntry struct {
	item  ItemID
	group *compiledGroup
}

type groupEntry struct {
	item   ItemID
	weight uint64
}

type compiledGroup struct {
	id              GroupID
	entries         []groupEntry
	total           *big.Int
	normalized      []uint64
	normalizedTotal uint64
}

type drawChoice struct {
	group  *compiledGroup
	entry  *compiledEntry
	weight *big.Int
}

type compiledTable struct {
	id      string
	entries []DropEntry
	byItem  map[ItemID]*compiledEntry
	groups  []*compiledGroup
	choices []drawChoice
	total   *big.Int
}

type storedRoll struct {
	result RollResult
	trace  RollTrace
}

// DropRoll rolls from a fixed set of drop tables.
type DropRoll struct {
	mu sync.Mutex

	seed       uint64
	tableIDs   []string
	tables     map[string]*compiledTable
	badTables  map[string]struct{}
	seq        uint64
	rolls      map[RollID]storedRoll
	scopeCount map[ScopeID]int
	guarantees map[GroupID]int
}

// DropRoller is the exported name DropRoll is published under.
type DropRoller = DropRoll

// NewDropRoller indexes the given tables and seeds the random stream.
func NewDropRoller(tables []DropTable, seed uint64) *DropRoller {
	r := &DropRoller{
		seed:       seed,
		tables:     make(map[string]*compiledTable),
		badTables:  make(map[string]struct{}),
		rolls:      make(map[RollID]storedRoll),
		scopeCount: make(map[ScopeID]int),
		guarantees: make(map[GroupID]int),
	}

	for _, table := range tables {
		if err := validateTable(table); err != nil {
			if _, indexed := r.tables[table.ID]; !indexed {
				r.badTables[table.ID] = struct{}{}
			}
			continue
		}
		if _, exists := r.tables[table.ID]; exists {
			continue
		}

		delete(r.badTables, table.ID)
		r.tableIDs = append(r.tableIDs, table.ID)
		r.tables[table.ID] = compileTable(table)
	}

	return r
}

// Roll draws one request from its table.
func (r *DropRoller) Roll(req RollRequest) (RollResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.rollLocked(req)
}

func (r *DropRoller) rollLocked(req RollRequest) (RollResult, error) {
	if err := validateRequest(req); err != nil {
		return RollResult{}, err
	}

	if stored, ok := r.rolls[req.RollID]; ok {
		if stored.result.TableID != req.TableID {
			return RollResult{}, ErrRollIDConflict
		}
		return cloneResult(stored.result), nil
	}

	table, err := r.lookupTable(req.TableID)
	if err != nil {
		return RollResult{}, err
	}

	seq := r.seq + 1
	items, skipped, err := table.draw(req, r.seed, seq)
	if err != nil {
		return RollResult{}, err
	}

	result := RollResult{
		RollID:  req.RollID,
		TableID: req.TableID,
		Scope:   req.Scope,
		Items:   items,
		Seq:     seq,
	}
	trace := RollTrace{
		RollID:        req.RollID,
		Seq:           seq,
		Items:         cloneItems(items),
		SkippedGroups: cloneGroups(skipped),
		Rolled:        true,
	}

	r.rolls[req.RollID] = storedRoll{
		result: cloneResult(result),
		trace:  trace,
	}
	r.scopeCount[req.Scope]++
	r.seq = seq

	return result, nil
}

// RollBatch draws every request in order or rejects the whole batch.
func (r *DropRoller) RollBatch(reqs []RollRequest) ([]RollResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(reqs) > MaxBatchSize {
		return nil, ErrBatchTooLarge
	}

	results := make([]RollResult, 0, len(reqs))
	staged := make(map[RollID]storedRoll)
	stagedScopes := make(map[ScopeID]int)
	nextSeq := r.seq

	for _, req := range reqs {
		if err := validateRequest(req); err != nil {
			return nil, err
		}

		stored, found := staged[req.RollID]
		if !found {
			stored, found = r.rolls[req.RollID]
		}
		if found {
			if stored.result.TableID != req.TableID {
				return nil, ErrRollIDConflict
			}
			results = append(results, cloneResult(stored.result))
			continue
		}

		table, err := r.lookupTable(req.TableID)
		if err != nil {
			return nil, err
		}

		seq := nextSeq + 1
		items, skipped, err := table.draw(req, r.seed, seq)
		if err != nil {
			return nil, err
		}

		result := RollResult{
			RollID:  req.RollID,
			TableID: req.TableID,
			Scope:   req.Scope,
			Items:   items,
			Seq:     seq,
		}
		trace := RollTrace{
			RollID:        req.RollID,
			Seq:           seq,
			Items:         cloneItems(items),
			SkippedGroups: cloneGroups(skipped),
			Rolled:        true,
		}
		stored = storedRoll{
			result: cloneResult(result),
			trace:  trace,
		}
		staged[req.RollID] = stored
		stagedScopes[req.Scope]++
		nextSeq = seq
		results = append(results, result)
	}

	for id, stored := range staged {
		r.rolls[id] = stored
	}
	for scope, count := range stagedScopes {
		r.scopeCount[scope] += count
	}
	r.seq = nextSeq

	return results, nil
}

// Explain returns the trace of one stored roll.
func (r *DropRoller) Explain(rollID RollID) RollTrace {
	r.mu.Lock()
	defer r.mu.Unlock()

	stored, ok := r.rolls[rollID]
	if !ok {
		return RollTrace{RollID: rollID}
	}
	return cloneTrace(stored.trace)
}

// ApplyGuarantee moves the guarantee counter of one group and returns it.
func (r *DropRoller) ApplyGuarantee(group GroupID, counter int) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if counter < 0 {
		counter = 0
	}
	r.guarantees[group] = counter
	return counter
}

// Verify checks one result against its stored trace.
func (r *DropRoller) Verify(result RollResult) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	stored, ok := r.rolls[result.RollID]
	if !ok {
		return ErrUnknownRoll
	}
	if result.TableID != stored.result.TableID ||
		result.Scope != stored.result.Scope ||
		result.Seq != stored.trace.Seq ||
		len(result.Items) != len(stored.trace.Items) {
		return ErrVerifyFailed
	}
	for i, item := range result.Items {
		if item != stored.trace.Items[i] {
			return ErrVerifyFailed
		}
	}

	table := r.tables[stored.result.TableID]
	if table == nil {
		return ErrVerifyFailed
	}
	groupHits := make(map[GroupID]int)
	for _, item := range result.Items {
		entry, exists := table.byItem[item]
		if !exists {
			return ErrVerifyFailed
		}
		if entry.group != nil {
			groupHits[entry.group.id]++
			if groupHits[entry.group.id] > 1 {
				return ErrVerifyFailed
			}
		}
	}

	return nil
}

// Reset drops the stored rolls of one scope.
func (r *DropRoller) Reset(scope ScopeID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if scope == ScopeAll {
		r.rolls = make(map[RollID]storedRoll)
		r.scopeCount = make(map[ScopeID]int)
		return nil
	}

	for id, stored := range r.rolls {
		if stored.result.Scope == scope {
			delete(r.rolls, id)
		}
	}
	delete(r.scopeCount, scope)
	return nil
}

// Tables lists the table ids in registration order.
func (r *DropRoller) Tables() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	tables := make([]string, len(r.tableIDs))
	copy(tables, r.tableIDs)
	return tables
}

// Seq returns the number of random stream steps already consumed.
func (r *DropRoller) Seq() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.seq
}

// ScopeCount returns how many rolls are stored for one scope.
func (r *DropRoller) ScopeCount(scope ScopeID) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.scopeCount[scope]
}

// Guarantee reads the guarantee counter of one group.
func (r *DropRoller) Guarantee(group GroupID) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.guarantees[group]
}

// Entries returns a copy of one table.
func (r *DropRoller) Entries(table string) ([]DropEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	compiled, err := r.lookupTable(table)
	if err != nil {
		return nil, err
	}

	entries := make([]DropEntry, len(compiled.entries))
	copy(entries, compiled.entries)
	return entries, nil
}

func (r *DropRoller) lookupTable(id string) (*compiledTable, error) {
	if table, ok := r.tables[id]; ok {
		return table, nil
	}
	if _, bad := r.badTables[id]; bad {
		return nil, ErrBadTable
	}
	return nil, ErrUnknownTable
}

func validateRequest(req RollRequest) error {
	if req.RollID == "" || req.Count <= 0 || req.Count > MaxBatchSize {
		return ErrBadRequest
	}
	return nil
}

func validateTable(table DropTable) error {
	if table.ID == "" || len(table.Entries) == 0 {
		return ErrBadTable
	}

	seen := make(map[ItemID]struct{}, len(table.Entries))
	for _, entry := range table.Entries {
		if entry.Weight < 0 {
			return ErrBadTable
		}
		if _, duplicate := seen[entry.Item]; duplicate {
			return ErrBadTable
		}
		seen[entry.Item] = struct{}{}
	}
	return nil
}

func compileTable(table DropTable) *compiledTable {
	compiled := &compiledTable{
		id:     table.ID,
		byItem: make(map[ItemID]*compiledEntry, len(table.Entries)),
		total:  new(big.Int),
	}
	groups := make(map[GroupID]*compiledGroup)

	for _, source := range table.Entries {
		entry := source
		compiled.entries = append(compiled.entries, entry)

		weight := uint64(entry.Weight)
		compiledEntry := &compiledEntry{
			item: entry.Item,
		}
		compiled.byItem[entry.Item] = compiledEntry

		if entry.Weight > 0 {
			compiled.total.Add(compiled.total, big.NewInt(entry.Weight))
		}

		if entry.Group == "" {
			if entry.Weight > 0 {
				compiled.choices = append(compiled.choices, drawChoice{
					entry:  compiledEntry,
					weight: big.NewInt(entry.Weight),
				})
			}
			continue
		}

		group := groups[entry.Group]
		if group == nil {
			group = &compiledGroup{
				id:    entry.Group,
				total: new(big.Int),
			}
			groups[entry.Group] = group
			compiled.groups = append(compiled.groups, group)
			compiled.choices = append(compiled.choices, drawChoice{
				group: group,
			})
		}
		compiledEntry.group = group
		group.entries = append(group.entries, groupEntry{
			item:   entry.Item,
			weight: weight,
		})
		if entry.Weight > 0 {
			group.total.Add(group.total, big.NewInt(entry.Weight))
		}
	}

	for _, group := range compiled.groups {
		normalizeGroup(group)
	}

	return compiled
}

func normalizeGroup(group *compiledGroup) {
	group.normalized = make([]uint64, len(group.entries))
	if group.total.Sign() <= 0 {
		return
	}

	if group.total.IsInt64() && group.total.Int64() <= int64(maxGroupWeight) {
		for i, entry := range group.entries {
			group.normalized[i] = entry.weight
			group.normalizedTotal += entry.weight
		}
		return
	}

	target := big.NewInt(int64(maxGroupWeight))
	normalizedSum := uint64(0)
	for i, entry := range group.entries {
		if entry.weight == 0 {
			continue
		}
		numerator := new(big.Int).Mul(
			new(big.Int).SetUint64(entry.weight),
			target,
		)
		scaled := new(big.Int).Quo(numerator, group.total)
		group.normalized[i] = scaled.Uint64()
		normalizedSum += group.normalized[i]
	}

	leftover := maxGroupWeight - normalizedSum
	order := make([]int, 0, len(group.entries))
	for i, entry := range group.entries {
		if entry.weight > 0 {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		return group.entries[order[i]].weight > group.entries[order[j]].weight
	})
	for i := 0; leftover > 0 && len(order) > 0; i++ {
		group.normalized[order[i%len(order)]]++
		leftover--
	}
	group.normalizedTotal = maxGroupWeight
}

func (table *compiledTable) draw(req RollRequest, seed, seq uint64) ([]ItemID, []GroupID, error) {
	if table.total.Sign() == 0 {
		return nil, nil, ErrBadRequest
	}

	rng := rand.New(rand.NewSource(int64(seed ^ seq)))
	items := make([]ItemID, 0, req.Count)
	skipped := make([]GroupID, 0)
	activeGroups := make(map[*compiledGroup]bool, len(table.groups))

	for _, group := range table.groups {
		if group.total.Sign() == 0 {
			skipped = append(skipped, group.id)
			continue
		}
		activeGroups[group] = true
	}

	for len(items) < req.Count {
		total := new(big.Int)
		for i := range table.choices {
			choice := &table.choices[i]
			if choice.group != nil {
				if !activeGroups[choice.group] {
					continue
				}
				total.Add(total, choice.group.total)
				continue
			}
			total.Add(total, choice.weight)
		}
		if total.Sign() == 0 {
			break
		}

		target := randomBelow(rng, total)
		cumulative := new(big.Int)
		chosen := -1
		for i := range table.choices {
			choice := &table.choices[i]
			weight := choice.weight
			if choice.group != nil {
				if !activeGroups[choice.group] {
					continue
				}
				weight = choice.group.total
			}
			cumulative.Add(cumulative, weight)
			if target.Cmp(cumulative) < 0 {
				chosen = i
				break
			}
		}
		if chosen < 0 {
			break
		}

		choice := &table.choices[chosen]
		if choice.group == nil {
			items = append(items, choice.entry.item)
			continue
		}

		item, ok := choice.group.pick(rng)
		if !ok {
			break
		}
		items = append(items, item)
		delete(activeGroups, choice.group)
	}

	return items, skipped, nil
}

func (group *compiledGroup) pick(rng *rand.Rand) (ItemID, bool) {
	if group.normalizedTotal == 0 {
		return "", false
	}

	target := uint64(rng.Int63n(int64(group.normalizedTotal)))
	cumulative := uint64(0)
	for i, entry := range group.entries {
		if group.normalized[i] == 0 {
			continue
		}
		cumulative += group.normalized[i]
		if target < cumulative {
			return entry.item, true
		}
	}
	return "", false
}

func randomBelow(rng *rand.Rand, limit *big.Int) *big.Int {
	if limit.IsInt64() {
		return big.NewInt(rng.Int63n(limit.Int64()))
	}
	return new(big.Int).Rand(rng, limit)
}

func cloneResult(result RollResult) RollResult {
	result.Items = cloneItems(result.Items)
	return result
}

func cloneTrace(trace RollTrace) RollTrace {
	trace.Items = cloneItems(trace.Items)
	trace.SkippedGroups = cloneGroups(trace.SkippedGroups)
	return trace
}

func cloneItems(items []ItemID) []ItemID {
	if len(items) == 0 {
		return nil
	}
	cloned := make([]ItemID, len(items))
	copy(cloned, items)
	return cloned
}

func cloneGroups(groups []GroupID) []GroupID {
	if len(groups) == 0 {
		return nil
	}
	cloned := make([]GroupID, len(groups))
	copy(cloned, groups)
	return cloned
}

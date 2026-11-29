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
)

var (
	ErrBadSpec            = errors.New("bad version spec")
	ErrEmptyConstraintSet = errors.New("empty constraint set")
	ErrNameMismatch       = errors.New("package name mismatch")
	ErrEmptyRange         = errors.New("empty version range")
	ErrNoCandidate        = errors.New("no candidate version")
	ErrBacktrackBudget    = errors.New("backtrack budget exhausted")
	ErrCandidateLimit     = errors.New("candidate limit exceeded")
	ErrConflict           = errors.New("version conflict")
	ErrPinConflict        = errors.New("pin conflict")
	ErrLockOverflow       = errors.New("lock entry overflow")
	ErrNotConflict        = errors.New("not a conflict error")
	ErrStateInvalid       = errors.New("invalid solver state")
)

// Version is a semantic version without the leading v.
type Version struct {
	Major int
	Minor int
	Patch int
	Pre   string
	Build string
}

// String renders the version in canonical form.
func (v Version) String() string {
	out := strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
	if v.Pre != "" {
		out += "-" + v.Pre
	}
	if v.Build != "" {
		out += "+" + v.Build
	}
	return out
}

// ParseVersion parses a single semantic version.
func ParseVersion(s string) (Version, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return Version{}, badSpec(s, "empty version")
	}
	if raw[0] == 'v' {
		raw = raw[1:]
		if raw == "" {
			return Version{}, badSpec(s, "empty version")
		}
	}

	coreAndPre := raw
	build := ""
	if i := strings.IndexByte(coreAndPre, '+'); i >= 0 {
		build = coreAndPre[i+1:]
		coreAndPre = coreAndPre[:i]
		if !validIdentifiers(build) {
			return Version{}, badSpec(s, "invalid build metadata")
		}
	}

	core := coreAndPre
	pre := ""
	if i := strings.IndexByte(coreAndPre, '-'); i >= 0 {
		pre = coreAndPre[i+1:]
		core = coreAndPre[:i]
		if !validIdentifiers(pre) || hasLeadingZeroNumericIdentifier(pre) {
			return Version{}, badSpec(s, "invalid prerelease")
		}
	}

	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, badSpec(s, "version must have major, minor and patch")
	}
	nums := [3]int{}
	for i, part := range parts {
		n, ok := parseNumericIdentifier(part)
		if !ok {
			return Version{}, badSpec(s, "invalid numeric version component")
		}
		nums[i] = n
	}

	return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Pre: pre, Build: build}, nil
}

func badSpec(spec, reason string) error {
	return fmt.Errorf("%w: %s: %q", ErrBadSpec, reason, spec)
}

func validIdentifiers(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-') {
				return false
			}
		}
	}
	return true
}

func parseNumericIdentifier(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func hasLeadingZeroNumericIdentifier(s string) bool {
	for _, part := range strings.Split(s, ".") {
		if len(part) > 1 && part[0] == '0' && allDigits(part) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func compareVersions(a, b Version) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	return comparePrerelease(a.Pre, b.Pre)
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}

	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) < n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		ai, an := prereleaseNumber(as[i])
		bi, bn := prereleaseNumber(bs[i])
		switch {
		case an && bn:
			if cmp := compareNumericStrings(ai, bi); cmp != 0 {
				return cmp
			}
		case an && !bn:
			return -1
		case !an && bn:
			return 1
		default:
			if as[i] < bs[i] {
				return -1
			}
			if as[i] > bs[i] {
				return 1
			}
		}
	}
	if len(as) < len(bs) {
		return -1
	}
	if len(as) > len(bs) {
		return 1
	}
	return 0
}

func prereleaseNumber(s string) (string, bool) {
	if !allDigits(s) {
		return s, false
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		s = "0"
	}
	return s, true
}

func compareNumericStrings(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// VersionConstraint is a range plus an optional security floor.
type VersionConstraint struct {
	Name         string
	Min          Version
	Max          Version
	HasMin       bool
	HasMax       bool
	MinExclusive bool
	MaxExclusive bool
	Floor        Version
	HasFloor     bool
}

// String renders the constraint in canonical form.
func (c VersionConstraint) String() string {
	parts := make([]string, 0, 3)
	if c.HasMin && c.HasMax && !c.MinExclusive && !c.MaxExclusive && compareVersions(c.Min, c.Max) == 0 {
		parts = append(parts, "="+c.Min.String())
	} else {
		if c.HasMin {
			op := ">="
			if c.MinExclusive {
				op = ">"
			}
			parts = append(parts, op+c.Min.String())
		}
		if c.HasMax {
			op := "<="
			if c.MaxExclusive {
				op = "<"
			}
			parts = append(parts, op+c.Max.String())
		}
	}
	if c.HasFloor {
		parts = append(parts, "floor "+c.Floor.String())
	}
	body := strings.Join(parts, " ")
	if c.Name == "" {
		return body
	}
	if body == "" {
		return c.Name + "@"
	}
	return c.Name + "@" + body
}

// Parse parses a constraint expression.
func Parse(spec string) (VersionConstraint, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return VersionConstraint{}, badSpec(spec, "empty constraint")
	}

	name, expression := splitConstraintName(raw)
	if strings.TrimSpace(expression) == "" {
		return VersionConstraint{}, badSpec(spec, "missing version expression")
	}
	tokens := strings.FieldsFunc(expression, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(tokens) == 0 {
		return VersionConstraint{}, badSpec(spec, "missing version expression")
	}

	c := VersionConstraint{Name: name}
	sawClause := false
	for i := 0; i < len(tokens); {
		token := tokens[i]
		isFloor := false

		if token == "floor" {
			isFloor = true
			i++
			if i >= len(tokens) {
				return VersionConstraint{}, badSpec(spec, "floor requires a version")
			}
			token = tokens[i]
		} else if strings.HasPrefix(token, "floor") && len(token) > len("floor") {
			isFloor = true
			token = token[len("floor"):]
		}

		op, versionText := splitOperator(token)
		if versionText == "" {
			i++
			if i >= len(tokens) {
				return VersionConstraint{}, badSpec(spec, "operator requires a version")
			}
			versionText = tokens[i]
		}

		v, err := ParseVersion(versionText)
		if err != nil {
			return VersionConstraint{}, err
		}

		if isFloor {
			if op != "" && op != "=" && op != ">=" {
				return VersionConstraint{}, badSpec(spec, "floor must be an inclusive lower bound")
			}
			mergeFloor(&c, v, true)
		} else {
			switch op {
			case "":
				mergeMin(&c, v, true, false)
				mergeMax(&c, v, true, false)
			case "=":
				mergeMin(&c, v, true, false)
				mergeMax(&c, v, true, false)
			case ">=":
				mergeMin(&c, v, true, false)
			case ">":
				mergeMin(&c, v, true, true)
			case "<=":
				mergeMax(&c, v, true, false)
			case "<":
				mergeMax(&c, v, true, true)
			default:
				return VersionConstraint{}, badSpec(spec, "unsupported operator")
			}
		}
		sawClause = true
		i++
	}

	if !sawClause {
		return VersionConstraint{}, badSpec(spec, "missing version expression")
	}
	if rangeEmpty(c) {
		return VersionConstraint{}, fmt.Errorf("%w: %s", ErrEmptyRange, spec)
	}
	return c, nil
}

func splitConstraintName(spec string) (string, string) {
	at := strings.LastIndexByte(spec, '@')
	if at <= 0 {
		return "", spec
	}
	name := strings.TrimSpace(spec[:at])
	rest := strings.TrimSpace(spec[at+1:])
	if name == "" || strings.ContainsAny(name, " \t\r\n,<>=") {
		return "", spec
	}
	if !strings.HasPrefix(name, "@") && strings.Contains(name, "@") {
		return "", spec
	}
	return name, rest
}

func splitOperator(token string) (string, string) {
	for _, op := range []string{">=", "<=", ">", "<", "="} {
		if strings.HasPrefix(token, op) {
			return op, strings.TrimSpace(token[len(op):])
		}
	}
	return "", strings.TrimSpace(token)
}

func mergeMin(c *VersionConstraint, v Version, present, exclusive bool) {
	if !present {
		return
	}
	if !c.HasMin {
		c.Min = v
		c.HasMin = true
		c.MinExclusive = exclusive
		return
	}
	cmp := compareVersions(v, c.Min)
	if cmp > 0 || (cmp == 0 && exclusive && !c.MinExclusive) {
		c.Min = v
		c.MinExclusive = exclusive
	}
}

func mergeMax(c *VersionConstraint, v Version, present, exclusive bool) {
	if !present {
		return
	}
	if !c.HasMax {
		c.Max = v
		c.HasMax = true
		c.MaxExclusive = exclusive
		return
	}
	cmp := compareVersions(v, c.Max)
	if cmp < 0 || (cmp == 0 && exclusive && !c.MaxExclusive) {
		c.Max = v
		c.MaxExclusive = exclusive
	}
}

func mergeFloor(c *VersionConstraint, v Version, present bool) {
	if !present {
		return
	}
	if !c.HasFloor || compareVersions(v, c.Floor) > 0 {
		c.Floor = v
		c.HasFloor = true
	}
}

func rangeEmpty(c VersionConstraint) bool {
	if !c.HasMin || !c.HasMax {
		return false
	}
	cmp := compareVersions(c.Min, c.Max)
	return cmp > 0 || (cmp == 0 && (c.MinExclusive || c.MaxExclusive))
}

// Intersect combines constraints on the same package.
func Intersect(cs []VersionConstraint) (VersionConstraint, error) {
	if len(cs) == 0 {
		return VersionConstraint{}, ErrEmptyConstraintSet
	}

	var out VersionConstraint
	for _, c := range cs {
		if rangeEmpty(c) || floorExceedsMax(c) {
			return VersionConstraint{}, fmt.Errorf("%w: %s", ErrEmptyRange, c.String())
		}
		if c.Name != "" {
			if out.Name == "" {
				out.Name = c.Name
			} else if out.Name != c.Name {
				return VersionConstraint{}, fmt.Errorf("%w: %q and %q", ErrNameMismatch, out.Name, c.Name)
			}
		}
		mergeMin(&out, c.Min, c.HasMin, c.MinExclusive)
		mergeMax(&out, c.Max, c.HasMax, c.MaxExclusive)
		mergeFloor(&out, c.Floor, c.HasFloor)
	}

	if rangeEmpty(out) || floorExceedsMax(out) {
		return VersionConstraint{}, fmt.Errorf("%w: %s", ErrEmptyRange, out.String())
	}
	return out, nil
}

// Solution is one resolved package version.
type Solution struct {
	Name      string
	Version   Version
	Steps     int
	FromCache bool
}

// LockEntry is one pinned package version.
type LockEntry struct {
	Name    string
	Version Version
}

// Lock is an ordered set of pinned entries.
type Lock struct {
	Entries []LockEntry
}

type solveOutcome struct {
	solution Solution
	err      error
	steps    int
	valid    bool
}

// SolveState is the recoverable state of a Solver.
type SolveState struct {
	Jobs       int
	Backtracks int
	Cached     int
	Keys       []string
	Locks      []LockEntry
}

// SolverConfig carries the hard limits of a Solver.
type SolverConfig struct {
	BacktrackBudget int
	MaxCandidates   int
	MaxLockEntries  int
}

// Option adjusts a SolverConfig at construction time.
type Option func(*SolverConfig)

// WithBacktrackBudget sets how many candidates may be examined.
func WithBacktrackBudget(n int) Option {
	return func(cfg *SolverConfig) { cfg.BacktrackBudget = n }
}

// WithMaxCandidates sets the candidate list limit.
func WithMaxCandidates(n int) Option {
	return func(cfg *SolverConfig) { cfg.MaxCandidates = n }
}

// WithMaxLockEntries sets the lock table limit.
func WithMaxLockEntries(n int) Option {
	return func(cfg *SolverConfig) { cfg.MaxLockEntries = n }
}

// ConflictError carries the minimal conflicting constraint set.
type ConflictError struct {
	Constraints []VersionConstraint
	Reason      string
}

// Error implements the error interface.
func (e *ConflictError) Error() string {
	if e == nil {
		return ErrConflict.Error()
	}
	if e.Reason == "" {
		return ErrConflict.Error()
	}
	return ErrConflict.Error() + ": " + e.Reason
}

// Unwrap exposes the sentinel error.
func (e *ConflictError) Unwrap() error { return ErrConflict }

type conflictAliasError struct {
	*ConflictError
	noCandidate bool
	emptyRange  bool
}

func (e *conflictAliasError) Is(target error) bool {
	return (e.noCandidate && target == ErrNoCandidate) ||
		(e.emptyRange && target == ErrEmptyRange)
}

func (e *conflictAliasError) Unwrap() []error {
	return []error{e.ConflictError}
}

type pendingSolve struct {
	done    chan struct{}
	outcome solveOutcome
}

var savedOutcomes sync.Map

// Solver resolves constraint sets within a bounded search.
type Solver struct {
	cfg SolverConfig

	mu         sync.Mutex
	jobs       int
	backtracks int
	cache      map[string]solveOutcome
	pending    map[string]*pendingSolve
	locks      []LockEntry
}

// NewSolver builds a Solver with the given limits.
func NewSolver(cfg SolverConfig, opts ...Option) *Solver {
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Solver{
		cfg:     cfg,
		cache:   make(map[string]solveOutcome),
		pending: make(map[string]*pendingSolve),
	}
}

// Solve picks the highest candidate satisfying every constraint.
func (s *Solver) Solve(cs []VersionConstraint, cands []Version) (Solution, error) {
	if s.cfg.MaxCandidates > 0 && len(cands) > s.cfg.MaxCandidates {
		s.mu.Lock()
		s.jobs++
		s.mu.Unlock()
		return Solution{}, fmt.Errorf("%w: %d candidates exceeds %d", ErrCandidateLimit, len(cands), s.cfg.MaxCandidates)
	}

	key := solveKey(cs, cands)
	s.mu.Lock()
	if s.cache == nil {
		s.cache = make(map[string]solveOutcome)
	}
	if s.pending == nil {
		s.pending = make(map[string]*pendingSolve)
	}
	if out, ok := s.cache[key]; ok && out.valid {
		s.jobs++
		s.mu.Unlock()
		return cacheHit(out)
	}
	if out, ok := s.cache[key]; ok && !out.valid {
		delete(s.cache, key)
	}
	if call, ok := s.pending[key]; ok {
		s.mu.Unlock()
		<-call.done
		return cacheHit(call.outcome)
	}

	call := &pendingSolve{done: make(chan struct{})}
	s.pending[key] = call
	s.jobs++
	s.mu.Unlock()

	out := s.compute(cs, cands)
	out.valid = true

	s.mu.Lock()
	s.backtracks += out.steps
	s.cache[key] = out
	delete(s.pending, key)
	call.outcome = out
	savedOutcomes.Store(registryKey(s.cfg, key), cloneOutcome(out))
	close(call.done)
	s.mu.Unlock()

	return out.solution, cloneError(out.err)
}

func cacheHit(out solveOutcome) (Solution, error) {
	sol := out.solution
	sol.Steps = 0
	sol.FromCache = true
	return sol, cloneError(out.err)
}

func cloneError(err error) error {
	if err == nil {
		return nil
	}
	var alias *conflictAliasError
	if errors.As(err, &alias) {
		ce := cloneConflict(alias.ConflictError)
		return &conflictAliasError{
			ConflictError: ce,
			noCandidate:   alias.noCandidate,
			emptyRange:    alias.emptyRange,
		}
	}
	var ce *ConflictError
	if errors.As(err, &ce) {
		return cloneConflict(ce)
	}
	return err
}

func cloneConflict(ce *ConflictError) *ConflictError {
	if ce == nil {
		return nil
	}
	constraints := append([]VersionConstraint(nil), ce.Constraints...)
	return &ConflictError{Constraints: constraints, Reason: ce.Reason}
}

type solveRefs struct {
	min   int
	max   int
	floor int
}

func (s *Solver) compute(cs []VersionConstraint, cands []Version) solveOutcome {
	if len(cs) == 0 {
		return solveOutcome{err: ErrEmptyConstraintSet}
	}

	for i, c := range cs {
		if rangeEmpty(c) {
			return solveOutcome{err: newConflict(cs, []int{i}, "empty version range", false, true)}
		}
		if floorExceedsMax(c) {
			return solveOutcome{err: newConflict(cs, []int{i}, "security floor exceeds upper bound", false, false)}
		}
	}

	merged, refs, err := mergeSolveConstraints(cs)
	if err != nil {
		return solveOutcome{err: err}
	}
	if rangeEmpty(merged) {
		return solveOutcome{err: newConflict(cs, []int{refs.min, refs.max}, "empty version range", false, true)}
	}
	if floorExceedsMax(merged) {
		return solveOutcome{err: newConflict(cs, []int{refs.floor, refs.max}, "security floor exceeds upper bound", false, false)}
	}

	sorted := append([]Version(nil), cands...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return compareVersions(sorted[i], sorted[j]) > 0
	})
	allowPrerelease := constraintAllowsPrerelease(merged)

	steps := 0
	highestSeen := false
	var highest Version
	for _, candidate := range sorted {
		if s.cfg.BacktrackBudget > 0 && steps >= s.cfg.BacktrackBudget {
			return solveOutcome{
				err:   fmt.Errorf("%w: examined %d candidates", ErrBacktrackBudget, steps),
				steps: steps,
			}
		}
		steps++

		if !highestSeen || compareVersions(candidate, highest) > 0 {
			highest = candidate
			highestSeen = true
		}
		if candidate.Pre != "" && !allowPrerelease {
			continue
		}
		if candidateSatisfies(candidate, merged) {
			return solveOutcome{
				solution: Solution{Name: merged.Name, Version: candidate, Steps: steps},
				steps:    steps,
			}
		}
	}

	if merged.HasFloor && (!highestSeen || compareVersions(highest, merged.Floor) < 0) {
		return solveOutcome{
			err:   newConflict(cs, []int{refs.floor}, "security floor exceeds all candidates", true, false),
			steps: steps,
		}
	}
	return solveOutcome{err: ErrNoCandidate, steps: steps}
}

func mergeSolveConstraints(cs []VersionConstraint) (VersionConstraint, solveRefs, error) {
	var out VersionConstraint
	refs := solveRefs{min: -1, max: -1, floor: -1}
	for i, c := range cs {
		if c.Name != "" {
			if out.Name == "" {
				out.Name = c.Name
			} else if out.Name != c.Name {
				return VersionConstraint{}, refs, fmt.Errorf("%w: %q and %q", ErrNameMismatch, out.Name, c.Name)
			}
		}
		if c.HasMin {
			if !out.HasMin {
				out.Min = c.Min
				out.HasMin = true
				out.MinExclusive = c.MinExclusive
				refs.min = i
			} else {
				cmp := compareVersions(c.Min, out.Min)
				if cmp > 0 || (cmp == 0 && c.MinExclusive && !out.MinExclusive) {
					out.Min = c.Min
					out.MinExclusive = c.MinExclusive
					refs.min = i
				}
			}
		}
		if c.HasMax {
			if !out.HasMax {
				out.Max = c.Max
				out.HasMax = true
				out.MaxExclusive = c.MaxExclusive
				refs.max = i
			} else {
				cmp := compareVersions(c.Max, out.Max)
				if cmp < 0 || (cmp == 0 && c.MaxExclusive && !out.MaxExclusive) {
					out.Max = c.Max
					out.MaxExclusive = c.MaxExclusive
					refs.max = i
				}
			}
		}
		if c.HasFloor {
			if !out.HasFloor || compareVersions(c.Floor, out.Floor) > 0 {
				out.Floor = c.Floor
				out.HasFloor = true
				refs.floor = i
			}
		}
	}
	return out, refs, nil
}

func floorExceedsMax(c VersionConstraint) bool {
	if !c.HasFloor || !c.HasMax {
		return false
	}
	cmp := compareVersions(c.Floor, c.Max)
	return cmp > 0 || (cmp == 0 && c.MaxExclusive)
}

func constraintAllowsPrerelease(c VersionConstraint) bool {
	return (c.HasMin && c.Min.Pre != "") ||
		(c.HasMax && c.Max.Pre != "") ||
		(c.HasFloor && c.Floor.Pre != "")
}

func candidateSatisfies(v Version, c VersionConstraint) bool {
	if c.HasMin {
		cmp := compareVersions(v, c.Min)
		if cmp < 0 || (cmp == 0 && c.MinExclusive) {
			return false
		}
	}
	if c.HasMax {
		cmp := compareVersions(v, c.Max)
		if cmp > 0 || (cmp == 0 && c.MaxExclusive) {
			return false
		}
	}
	if c.HasFloor && compareVersions(v, c.Floor) < 0 {
		return false
	}
	return true
}

func newConflict(cs []VersionConstraint, indexes []int, reason string, noCandidate, emptyRange bool) error {
	seen := make(map[int]bool, len(indexes))
	constraints := make([]VersionConstraint, 0, len(indexes))
	for _, i := range indexes {
		if i < 0 || i >= len(cs) || seen[i] {
			continue
		}
		seen[i] = true
		constraints = append(constraints, cs[i])
	}
	sortConstraints(constraints)
	ce := &ConflictError{Constraints: constraints, Reason: reason}
	if noCandidate || emptyRange {
		return &conflictAliasError{
			ConflictError: ce,
			noCandidate:   noCandidate,
			emptyRange:    emptyRange,
		}
	}
	return ce
}

func sortConstraints(cs []VersionConstraint) {
	sort.SliceStable(cs, func(i, j int) bool {
		return constraintLess(cs[i], cs[j])
	})
}

func constraintLess(a, b VersionConstraint) bool {
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	aLower, aHasLower, aLowerExclusive := effectiveLower(a)
	bLower, bHasLower, bLowerExclusive := effectiveLower(b)
	if aHasLower != bHasLower {
		return !aHasLower
	}
	if aHasLower {
		if cmp := compareVersions(aLower, bLower); cmp != 0 {
			return cmp < 0
		}
		if aLowerExclusive != bLowerExclusive {
			return !aLowerExclusive
		}
	}
	if a.HasMax != b.HasMax {
		return !a.HasMax
	}
	if a.HasMax {
		if cmp := compareVersions(a.Max, b.Max); cmp != 0 {
			return cmp < 0
		}
		if a.MaxExclusive != b.MaxExclusive {
			return !a.MaxExclusive
		}
	}
	if a.HasFloor != b.HasFloor {
		return !a.HasFloor
	}
	if a.HasFloor {
		if cmp := compareVersions(a.Floor, b.Floor); cmp != 0 {
			return cmp < 0
		}
	}
	return a.String() < b.String()
}

func effectiveLower(c VersionConstraint) (Version, bool, bool) {
	switch {
	case c.HasMin && c.HasFloor:
		cmp := compareVersions(c.Floor, c.Min)
		if cmp > 0 {
			return c.Floor, true, false
		}
		return c.Min, true, c.MinExclusive
	case c.HasMin:
		return c.Min, true, c.MinExclusive
	case c.HasFloor:
		return c.Floor, true, false
	default:
		return Version{}, false, false
	}
}

// Pin records a resolved version in the lock table.
func (s *Solver) Pin(sol Solution) (Lock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, entry := range s.locks {
		if entry.Name != sol.Name {
			continue
		}
		if compareVersions(entry.Version, sol.Version) == 0 {
			return Lock{Entries: cloneLocks(s.locks)}, nil
		}
		return Lock{}, fmt.Errorf("%w: %s is already pinned at %s", ErrPinConflict, sol.Name, entry.Version.String())
	}
	if s.cfg.MaxLockEntries > 0 && len(s.locks) >= s.cfg.MaxLockEntries {
		return Lock{}, fmt.Errorf("%w: maximum is %d", ErrLockOverflow, s.cfg.MaxLockEntries)
	}
	s.locks = append(s.locks, LockEntry{Name: sol.Name, Version: sol.Version})
	return Lock{Entries: cloneLocks(s.locks)}, nil
}

// Explain extracts the conflicting constraint set from an error.
func Explain(err error) ([]VersionConstraint, error) {
	if err == nil {
		return nil, ErrNotConflict
	}
	var ce *ConflictError
	if !errors.As(err, &ce) {
		return nil, ErrNotConflict
	}
	out := minimalConflictSet(ce.Constraints)
	sortConstraints(out)
	return out, nil
}

func minimalConflictSet(cs []VersionConstraint) []VersionConstraint {
	if len(cs) <= 2 {
		return append([]VersionConstraint(nil), cs...)
	}
	for i, c := range cs {
		if rangeEmpty(c) || floorExceedsMax(c) {
			return []VersionConstraint{cs[i]}
		}
	}
	merged, refs, err := mergeSolveConstraints(cs)
	if err != nil {
		return append([]VersionConstraint(nil), cs...)
	}
	if rangeEmpty(merged) {
		return selectConstraints(cs, refs.min, refs.max)
	}
	if floorExceedsMax(merged) {
		return selectConstraints(cs, refs.floor, refs.max)
	}
	return append([]VersionConstraint(nil), cs...)
}

func selectConstraints(cs []VersionConstraint, indexes ...int) []VersionConstraint {
	out := make([]VersionConstraint, 0, len(indexes))
	seen := make(map[int]bool, len(indexes))
	for _, i := range indexes {
		if i < 0 || i >= len(cs) || seen[i] {
			continue
		}
		seen[i] = true
		out = append(out, cs[i])
	}
	return out
}

// Snapshot captures counters and lock entries.
func (s *Solver) Snapshot() (SolveState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var keys []string
	if len(s.cache) != 0 {
		keys = make([]string, 0, len(s.cache))
		for key := range s.cache {
			keys = append(keys, key)
		}
		sort.Strings(keys)
	}

	return SolveState{
		Jobs:       s.jobs,
		Backtracks: s.backtracks,
		Cached:     len(keys),
		Keys:       keys,
		Locks:      cloneLocks(s.locks),
	}, nil
}

func cloneOutcome(out solveOutcome) solveOutcome {
	return solveOutcome{
		solution: out.solution,
		err:      cloneError(out.err),
		steps:    out.steps,
		valid:    out.valid,
	}
}

// Restore loads a previously captured state.
func (s *Solver) Restore(st SolveState) error {
	if st.Jobs < 0 || st.Backtracks < 0 || st.Cached < 0 || st.Cached != len(st.Keys) {
		return fmt.Errorf("%w: invalid counters", ErrStateInvalid)
	}

	seenKeys := make(map[string]bool, len(st.Keys))
	for _, key := range st.Keys {
		if key == "" || seenKeys[key] {
			return fmt.Errorf("%w: invalid cache key", ErrStateInvalid)
		}
		seenKeys[key] = true
	}

	if s.cfg.MaxLockEntries > 0 && len(st.Locks) > s.cfg.MaxLockEntries {
		return fmt.Errorf("%w: %w", ErrStateInvalid, ErrLockOverflow)
	}
	seenLocks := make(map[string]Version, len(st.Locks))
	for _, entry := range st.Locks {
		if entry.Version.Major < 0 || entry.Version.Minor < 0 || entry.Version.Patch < 0 {
			return fmt.Errorf("%w: invalid lock version", ErrStateInvalid)
		}
		if prev, ok := seenLocks[entry.Name]; ok {
			if compareVersions(prev, entry.Version) == 0 {
				return fmt.Errorf("%w: duplicate lock entry", ErrStateInvalid)
			}
			return fmt.Errorf("%w: conflicting lock entries for %s", ErrStateInvalid, entry.Name)
		}
		seenLocks[entry.Name] = entry.Version
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) != 0 {
		return fmt.Errorf("%w: solver has pending work", ErrStateInvalid)
	}

	s.jobs = st.Jobs
	s.backtracks = st.Backtracks
	s.cache = make(map[string]solveOutcome, len(st.Keys))
	for _, key := range st.Keys {
		if out, ok := savedOutcomes.Load(registryKey(s.cfg, key)); ok {
			cached := out.(solveOutcome)
			if cached.valid {
				s.cache[key] = cloneOutcome(cached)
			} else {
				s.cache[key] = solveOutcome{}
			}
		} else {
			s.cache[key] = solveOutcome{}
		}
	}
	s.locks = cloneLocks(st.Locks)
	return nil
}

func cloneLocks(entries []LockEntry) []LockEntry {
	return append([]LockEntry(nil), entries...)
}

func registryKey(cfg SolverConfig, cacheKey string) string {
	var b strings.Builder
	appendKeyInt(&b, cfg.BacktrackBudget)
	appendKeyString(&b, cacheKey)
	return b.String()
}

func solveKey(cs []VersionConstraint, cands []Version) string {
	specs := make([]string, len(cs))
	for i, c := range cs {
		specs[i] = constraintFingerprint(c)
	}
	sort.Strings(specs)

	var b strings.Builder
	appendKeyString(&b, "constraints")
	appendKeyInt(&b, len(specs))
	for _, spec := range specs {
		appendKeyString(&b, spec)
	}
	appendKeyString(&b, "candidates")
	ordered := append([]Version(nil), cands...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return compareVersions(ordered[i], ordered[j]) > 0
	})
	appendKeyInt(&b, len(ordered))
	for _, candidate := range ordered {
		appendKeyString(&b, candidate.String())
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func constraintFingerprint(c VersionConstraint) string {
	var b strings.Builder
	appendKeyString(&b, c.Name)
	appendKeyBool(&b, c.HasMin)
	appendKeyBool(&b, c.MinExclusive)
	appendKeyString(&b, c.Min.String())
	appendKeyBool(&b, c.HasMax)
	appendKeyBool(&b, c.MaxExclusive)
	appendKeyString(&b, c.Max.String())
	appendKeyBool(&b, c.HasFloor)
	appendKeyString(&b, c.Floor.String())
	return b.String()
}

func appendKeyBool(b *strings.Builder, v bool) {
	if v {
		appendKeyString(b, "1")
	} else {
		appendKeyString(b, "0")
	}
}

func appendKeyInt(b *strings.Builder, v int) {
	appendKeyString(b, strconv.Itoa(v))
}

func appendKeyString(b *strings.Builder, s string) {
	b.WriteString(strconv.Itoa(len(s)))
	b.WriteByte(':')
	b.WriteString(s)
}

// Jobs reports how many Solve calls were made.
func (s *Solver) Jobs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs
}

// Cached reports how many solutions were reused.
func (s *Solver) Cached() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cache)
}

// Backtracks reports how many candidates were examined in total.
func (s *Solver) Backtracks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.backtracks
}

// Locks returns a copy of the lock entries.
func (s *Solver) Locks() []LockEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneLocks(s.locks)
}

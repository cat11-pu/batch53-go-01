package task

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// MaxScanBytes is the hard ceiling for the scanned document prefix.
const MaxScanBytes = 64 << 10

// Doctype flag bits.
const (
	// FlagExternal marks a document with an external subset.
	FlagExternal uint8 = 1 << 0
	// FlagParam marks a document that declares parameter entities.
	FlagParam uint8 = 1 << 1
	// FlagOverflow marks a document that crossed an entity budget.
	FlagOverflow uint8 = 1 << 2
)

var (
	// ErrNoDoctype is returned when a document has no doctype.
	ErrNoDoctype = errors.New("no doctype")
	// ErrBadDoctype is returned when the doctype is malformed.
	ErrBadDoctype = errors.New("malformed doctype")
	// ErrTooLong is returned when the scanned prefix exceeds the ceiling.
	ErrTooLong = errors.New("document prefix too long")
	// ErrBadMax is returned when an entity budget is not positive.
	ErrBadMax = errors.New("bad entity budget")
	// ErrEntityBudget is returned when declarations exceed the budget.
	ErrEntityBudget = errors.New("entity budget exceeded")
	// ErrBadState is returned when a snapshot cannot be restored.
	ErrBadState = errors.New("bad gate state")
)

var errNeedMore = errors.New("need more input")

// Level is the doctype conclusion of one document.
type Level int

const (
	// LevelNone means the document carries no doctype.
	LevelNone Level = iota + 1
	// LevelInternal means only an internal subset is present.
	LevelInternal
	// LevelExternal means an external subset is referenced.
	LevelExternal
	// LevelParam means parameter entities are declared.
	LevelParam
	// LevelReject means the policy rejects the document.
	LevelReject
)

// String returns the textual name of the level.
func (l Level) String() string {
	switch l {
	case LevelNone:
		return "none"
	case LevelInternal:
		return "internal"
	case LevelExternal:
		return "external"
	case LevelParam:
		return "param"
	case LevelReject:
		return "reject"
	default:
		return "unknown"
	}
}

// Doctype is the scanned document type declaration.
type Doctype struct {
	Present        bool
	Name           string
	PublicID       string
	SystemID       string
	Entities       int
	ParamEntities  int
	Depth          int
	Flags          uint8
	Offset         int
	OverflowOffset int
	Excerpt        string

	hasInternal   bool
	entityOffsets []int
	paramOffsets  []int
	generalDecls  []string
	depthOffset   int
}

// Digest returns the stable fingerprint of a declaration.
func (d Doctype) Digest() string {
	h := sha256.New()
	writeString := func(s string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(s)))
		h.Write(size[:])
		io.WriteString(h, s)
	}
	if d.Present {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	if d.hasInternal {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	writeString(d.Name)
	writeString(d.PublicID)
	writeString(d.SystemID)
	var nums [24]byte
	binary.BigEndian.PutUint64(nums[0:8], uint64(int64(d.Entities)))
	binary.BigEndian.PutUint64(nums[8:16], uint64(int64(d.ParamEntities)))
	binary.BigEndian.PutUint64(nums[16:24], uint64(int64(d.Depth)))
	h.Write(nums[:])
	h.Write([]byte{d.Flags})
	return stringHex(h.Sum(nil))
}

func stringHex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = digits[v>>4]
		out[i*2+1] = digits[v&0x0f]
	}
	return string(out)
}

// Policy is the entity policy applied to one declaration.
type Policy struct {
	AllowInternalSubset bool
	AllowExternalSubset bool
	AllowParamEntities  bool
	MaxEntities         int
	MaxDepth            int
}

// Reason is one rejection cause with its byte offset.
type Reason struct {
	Code   string
	Offset int
}

// Verdict is the decision for one declaration.
type Verdict struct {
	Allowed bool
	Level   Level
	Reasons []Reason
	Digest  string
}

// AuditState is the restorable snapshot of an EntityGate.
type AuditState struct {
	ExternalAllowed bool
	Docs            int
	Rejects         int
	Entities        int
	Digests         []string

	records map[string]digestRecord
}

type digestRecord struct {
	allowed  bool
	level    Level
	reasons  []Reason
	entities int
}

// Option configures an EntityGate.
type Option func(*gateOptions)

type gateOptions struct {
	allowExternal bool
}

// WithExternalEntities toggles whether external subsets may be fetched.
func WithExternalEntities(allow bool) Option {
	return func(o *gateOptions) { o.allowExternal = allow }
}

// EntityGate keeps the per-digest decisions and their counters.
type EntityGate struct {
	mu       sync.Mutex
	cfg      gateOptions
	cache    map[string]digestRecord
	entities int
}

// NewEntityGate builds an EntityGate with the supplied options.
func NewEntityGate(opts ...Option) *EntityGate {
	g := &EntityGate{
		cache: make(map[string]digestRecord),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&g.cfg)
		}
	}
	return g
}

type locateStatus int

const (
	locateNone locateStatus = iota
	locateFound
	locateNeedMore
)

// Scan reads the document prefix and extracts its doctype.
func Scan(r io.Reader) (Doctype, error) {
	if r == nil {
		return Doctype{}, ErrBadDoctype
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(MaxScanBytes)+1))
	if err != nil {
		return Doctype{}, err
	}
	truncated := len(data) > MaxScanBytes
	if truncated {
		data = data[:MaxScanBytes]
	}

	start, status := locateDoctype(data)
	switch status {
	case locateNone:
		return Doctype{}, nil
	case locateNeedMore:
		if truncated {
			return Doctype{}, ErrTooLong
		}
		return Doctype{}, nil
	}

	d, err := parseDoctype(data, start, !truncated)
	if err != nil {
		if errors.Is(err, errNeedMore) {
			if truncated {
				return Doctype{}, ErrTooLong
			}
			return Doctype{}, ErrBadDoctype
		}
		return Doctype{}, err
	}
	d.Offset = start
	const excerptSize = 32
	from := start - excerptSize
	if from < 0 {
		from = 0
	}
	d.Excerpt = string(data[from:start])
	return d, nil
}

func locateDoctype(data []byte) (int, locateStatus) {
	bom := []byte{0xef, 0xbb, 0xbf}
	for i := 0; ; {
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i >= len(data) {
			return 0, locateNeedMore
		}
		if hasPrefix(data[i:], bom) {
			i += len(bom)
			continue
		}
		if data[i] != '<' {
			return 0, locateNone
		}
		if i+1 >= len(data) {
			return 0, locateNeedMore
		}
		switch data[i+1] {
		case '!':
			if hasPrefix(data[i:], []byte("<!DOCTYPE")) {
				return i, locateFound
			}
			if hasPrefix(data[i:], []byte("<!--")) {
				end := indexFrom(data, i+4, []byte("-->"))
				if end < 0 {
					return 0, locateNeedMore
				}
				i = end + 3
				continue
			}
			return 0, locateNone
		case '?':
			end := indexFrom(data, i+2, []byte("?>"))
			if end < 0 {
				return 0, locateNeedMore
			}
			i = end + 2
			continue
		default:
			return 0, locateNone
		}
	}
}

func parseDoctype(data []byte, start int, complete bool) (Doctype, error) {
	const keyword = "<!DOCTYPE"
	if start < 0 || start+len(keyword) > len(data) {
		if !complete {
			return Doctype{}, errNeedMore
		}
		return Doctype{}, ErrBadDoctype
	}
	d := Doctype{Present: true}
	i := start + len(keyword)
	if i >= len(data) {
		if !complete {
			return Doctype{}, errNeedMore
		}
		return Doctype{}, ErrBadDoctype
	}
	if !isXMLSpace(data[i]) {
		return Doctype{}, ErrBadDoctype
	}
	for i < len(data) && isXMLSpace(data[i]) {
		i++
	}
	if i >= len(data) {
		if !complete {
			return Doctype{}, errNeedMore
		}
		return Doctype{}, ErrBadDoctype
	}
	name, next, ok := parseName(data, i)
	if !ok {
		return Doctype{}, ErrBadDoctype
	}
	d.Name = name
	i = next

	j := i
	for j < len(data) && isXMLSpace(data[j]) {
		j++
	}
	if keywordAt(data, j, "SYSTEM") {
		p := j + len("SYSTEM")
		if p >= len(data) || !isXMLSpace(data[p]) {
			return Doctype{}, ErrBadDoctype
		}
		for p < len(data) && isXMLSpace(data[p]) {
			p++
		}
		value, end, err := parseQuoted(data, p, complete)
		if err != nil {
			return Doctype{}, err
		}
		d.SystemID = value
		d.Flags |= FlagExternal
		i = end
	} else if keywordAt(data, j, "PUBLIC") {
		p := j + len("PUBLIC")
		if p >= len(data) || !isXMLSpace(data[p]) {
			return Doctype{}, ErrBadDoctype
		}
		for p < len(data) && isXMLSpace(data[p]) {
			p++
		}
		publicID, end, err := parseQuoted(data, p, complete)
		if err != nil {
			return Doctype{}, err
		}
		p = end
		if p >= len(data) || !isXMLSpace(data[p]) {
			if p >= len(data) && !complete {
				return Doctype{}, errNeedMore
			}
			return Doctype{}, ErrBadDoctype
		}
		for p < len(data) && isXMLSpace(data[p]) {
			p++
		}
		systemID, end, err := parseQuoted(data, p, complete)
		if err != nil {
			return Doctype{}, err
		}
		d.PublicID = publicID
		d.SystemID = systemID
		d.Flags |= FlagExternal
		i = end
	}

	for i < len(data) && isXMLSpace(data[i]) {
		i++
	}
	if i >= len(data) {
		if !complete {
			return Doctype{}, errNeedMore
		}
		return Doctype{}, ErrBadDoctype
	}

	switch data[i] {
	case '>':
		return d, nil
	case '[':
		info, end, err := parseSubset(data, i+1, complete, false)
		if err != nil {
			return Doctype{}, err
		}
		i = end
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i >= len(data) {
			if !complete {
				return Doctype{}, errNeedMore
			}
			return Doctype{}, ErrBadDoctype
		}
		if data[i] != '>' {
			return Doctype{}, ErrBadDoctype
		}
		applySubset(&d, &info)
		return d, nil
	default:
		return Doctype{}, ErrBadDoctype
	}
}

func parseQuoted(data []byte, i int, complete bool) (string, int, error) {
	if i >= len(data) {
		if !complete {
			return "", i, errNeedMore
		}
		return "", i, ErrBadDoctype
	}
	quote := data[i]
	if quote != '"' && quote != '\'' {
		return "", i, ErrBadDoctype
	}
	for j := i + 1; j < len(data); j++ {
		if data[j] == quote {
			return string(data[i+1 : j]), j + 1, nil
		}
	}
	if !complete {
		return "", i, errNeedMore
	}
	return "", i, ErrBadDoctype
}

type subsetInfo struct {
	has           bool
	names         map[string]bool
	order         []string
	offsets       map[string]int
	entityOffsets []int
	paramOffsets  []int
	generalDecls  []string
	generalRaw    map[string]string
	refs          map[string][]string
	depth         int
	depthOffset   int
}

func newSubsetInfo() subsetInfo {
	return subsetInfo{
		names:       make(map[string]bool),
		offsets:     make(map[string]int),
		generalRaw:  make(map[string]string),
		refs:        make(map[string][]string),
		depthOffset: -1,
	}
}

func (s *subsetInfo) add(decl entityDecl) {
	prefix := "g:"
	if decl.param {
		prefix = "p:"
	}
	key := prefix + strings.ToLower(decl.name)
	if s.names[key] {
		return
	}
	s.names[key] = true
	s.order = append(s.order, key)
	s.offsets[key] = decl.offset
	s.refs[key] = decl.refs
	if decl.param {
		s.paramOffsets = append(s.paramOffsets, decl.offset)
	} else {
		s.entityOffsets = append(s.entityOffsets, decl.offset)
		s.generalDecls = append(s.generalDecls, decl.raw)
		s.generalRaw[key] = decl.raw
	}
}

func (s *subsetInfo) merge(other subsetInfo) {
	for _, key := range other.order {
		if s.names[key] {
			continue
		}
		s.names[key] = true
		s.order = append(s.order, key)
		s.offsets[key] = other.offsets[key]
		s.refs[key] = other.refs[key]
		if strings.HasPrefix(key, "p:") {
			s.paramOffsets = append(s.paramOffsets, other.offsets[key])
		} else {
			s.entityOffsets = append(s.entityOffsets, other.offsets[key])
			s.generalDecls = append(s.generalDecls, other.generalRaw[key])
			s.generalRaw[key] = other.generalRaw[key]
		}
	}
}

type entityDecl struct {
	param  bool
	name   string
	offset int
	raw    string
	refs   []string
}

func parseSubset(data []byte, i int, complete bool, conditional bool) (subsetInfo, int, error) {
	info := newSubsetInfo()
	info.has = true
	for {
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i >= len(data) {
			if !complete {
				return subsetInfo{}, i, errNeedMore
			}
			return subsetInfo{}, i, ErrBadDoctype
		}
		if conditional {
			if hasPrefix(data[i:], []byte("]]>")) {
				return info, i + 3, nil
			}
		} else if data[i] == ']' {
			return info, i + 1, nil
		}

		switch {
		case hasPrefix(data[i:], []byte("<!--")):
			end := indexFrom(data, i+4, []byte("-->"))
			if end < 0 {
				if !complete {
					return subsetInfo{}, i, errNeedMore
				}
				return subsetInfo{}, i, ErrBadDoctype
			}
			i = end + 3
		case hasPrefix(data[i:], []byte("<?")):
			end := indexFrom(data, i+2, []byte("?>"))
			if end < 0 {
				if !complete {
					return subsetInfo{}, i, errNeedMore
				}
				return subsetInfo{}, i, ErrBadDoctype
			}
			i = end + 2
		case hasPrefix(data[i:], []byte("<![")) && conditionalKeyword(data, i):
			kind, body, err := conditionalStart(data, i, complete)
			if err != nil {
				return subsetInfo{}, i, err
			}
			switch kind {
			case "IGNORE":
				end, err := conditionalEnd(data, body, complete)
				if err != nil {
					return subsetInfo{}, i, err
				}
				i = end
			case "INCLUDE":
				child, end, err := parseSubset(data, body, complete, true)
				if err != nil {
					return subsetInfo{}, i, err
				}
				info.merge(child)
				i = end
			default:
				return subsetInfo{}, i, ErrBadDoctype
			}
		case hasPrefix(data[i:], []byte("<!ENTITY")):
			decl, end, err := parseEntityDecl(data, i, complete)
			if err != nil {
				return subsetInfo{}, i, err
			}
			info.add(decl)
			i = end
		case data[i] == '<':
			end, err := skipMarkupDecl(data, i, complete)
			if err != nil {
				return subsetInfo{}, i, err
			}
			i = end
		case data[i] == '%':
			semi := indexByteFrom(data, i+1, ';')
			if semi < 0 {
				if !complete {
					return subsetInfo{}, i, errNeedMore
				}
				return subsetInfo{}, i, ErrBadDoctype
			}
			i = semi + 1
		default:
			i++
		}
	}
}

func parseEntityDecl(data []byte, start int, complete bool) (entityDecl, int, error) {
	const keyword = "<!ENTITY"
	decl := entityDecl{offset: start}
	i := start + len(keyword)
	if i >= len(data) {
		if !complete {
			return decl, start, errNeedMore
		}
		return decl, start, ErrBadDoctype
	}
	if !isXMLSpace(data[i]) {
		return decl, start, ErrBadDoctype
	}
	for i < len(data) && isXMLSpace(data[i]) {
		i++
	}
	if i >= len(data) {
		if !complete {
			return decl, start, errNeedMore
		}
		return decl, start, ErrBadDoctype
	}
	if data[i] == '%' {
		decl.param = true
		i++
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
	}
	name, next, ok := parseName(data, i)
	if !ok {
		return decl, start, ErrBadDoctype
	}
	decl.name = name
	i = next
	if i >= len(data) || !isXMLSpace(data[i]) {
		return decl, start, ErrBadDoctype
	}
	for i < len(data) && isXMLSpace(data[i]) {
		i++
	}
	if i >= len(data) {
		if !complete {
			return decl, start, errNeedMore
		}
		return decl, start, ErrBadDoctype
	}
	if data[i] == '>' || data[i] == '<' || data[i] == ']' {
		return decl, start, ErrBadDoctype
	}

	bodyStart := i
	var quote byte
	sawValue := false
	for ; i < len(data); i++ {
		c := data[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			sawValue = true
		case '>':
			if !sawValue {
				return decl, start, ErrBadDoctype
			}
			body := data[bodyStart:i]
			decl.raw = string(data[start : i+1])
			decl.refs = collectRefs(body)
			return decl, i + 1, nil
		case ']':
			return decl, start, ErrBadDoctype
		}
	}
	if !complete {
		return decl, start, errNeedMore
	}
	return decl, start, ErrBadDoctype
}

func collectRefs(body []byte) []string {
	refs := make([]string, 0, 2)
	for i := 0; i < len(body); i++ {
		var prefix string
		switch body[i] {
		case '&':
			prefix = "g:"
		case '%':
			prefix = "p:"
		default:
			continue
		}
		j := i + 1
		if j < len(body) && body[j] == '#' {
			continue
		}
		name, next, ok := parseName(body, j)
		if !ok || next >= len(body) || body[next] != ';' {
			continue
		}
		refs = append(refs, prefix+strings.ToLower(name))
		i = next
	}
	return refs
}

func skipMarkupDecl(data []byte, start int, complete bool) (int, error) {
	var quote byte
	for i := start + 1; i < len(data); i++ {
		c := data[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '>':
			return i + 1, nil
		}
	}
	if !complete {
		return start, errNeedMore
	}
	return start, ErrBadDoctype
}

func conditionalKeyword(data []byte, start int) bool {
	i := start + 3
	if i >= len(data) {
		return false
	}
	for i < len(data) && data[i] != '[' {
		if !isNameChar(data[i]) {
			return false
		}
		i++
	}
	return i < len(data) && data[i] == '['
}

func conditionalStart(data []byte, start int, complete bool) (string, int, error) {
	i := start + 3
	nameStart := i
	for i < len(data) && data[i] != '[' {
		if !isNameChar(data[i]) {
			return "", start, ErrBadDoctype
		}
		i++
	}
	if i >= len(data) {
		if !complete {
			return "", start, errNeedMore
		}
		return "", start, ErrBadDoctype
	}
	return string(data[nameStart:i]), i + 1, nil
}

func conditionalEnd(data []byte, i int, complete bool) (int, error) {
	depth := 1
	for i < len(data) {
		if hasPrefix(data[i:], []byte("<![")) && conditionalKeyword(data, i) {
			depth++
			i += 3
			continue
		}
		if hasPrefix(data[i:], []byte("]]>")) {
			depth--
			i += 3
			if depth == 0 {
				return i, nil
			}
			continue
		}
		i++
	}
	if !complete {
		return i, errNeedMore
	}
	return i, ErrBadDoctype
}

func applySubset(d *Doctype, info *subsetInfo) {
	d.hasInternal = info.has
	d.Entities = len(info.entityOffsets)
	d.ParamEntities = len(info.paramOffsets)
	if d.ParamEntities > 0 {
		d.Flags |= FlagParam
	}
	d.entityOffsets = append([]int(nil), info.entityOffsets...)
	d.paramOffsets = append([]int(nil), info.paramOffsets...)
	d.generalDecls = append([]string(nil), info.generalDecls...)
	computeDepth(info)
	d.Depth = info.depth
	d.depthOffset = info.depthOffset
}

func computeDepth(info *subsetInfo) {
	memo := make(map[string]int)
	state := make(map[string]uint8)
	var visit func(string) int
	visit = func(key string) int {
		switch state[key] {
		case 1:
			return 0
		case 2:
			return memo[key]
		}
		state[key] = 1
		best := 0
		for _, ref := range info.refs[key] {
			if !info.names[ref] {
				continue
			}
			if d := visit(ref); d > best {
				best = d
			}
		}
		state[key] = 2
		memo[key] = best + 1
		return memo[key]
	}
	for _, key := range info.order {
		depth := visit(key)
		if depth > info.depth {
			info.depth = depth
			info.depthOffset = info.offsets[key]
		}
	}
	if info.depth > 0 && info.depthOffset < 0 {
		info.depthOffset = info.offsets[info.order[0]]
	}
}

func hasInternalSubset(d Doctype) bool {
	return d.hasInternal || d.Entities > 0 || d.ParamEntities > 0 || d.Depth > 0 ||
		d.Flags&FlagParam != 0
}

// Decide applies a policy to a declaration.
func (g *EntityGate) Decide(d Doctype, pol Policy) (Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	candidate := evaluateDoctype(d, pol, g.cfg.allowExternal)
	digest := d.Digest()
	candidate.Digest = digest

	record, exists := g.cache[digest]
	entities := d.Entities
	if entities < 0 {
		entities = 0
	}
	if !exists {
		record = digestRecord{
			allowed:  candidate.Allowed,
			level:    candidate.Level,
			reasons:  cloneReasons(candidate.Reasons),
			entities: entities,
		}
		g.entities += entities
	} else {
		if !candidate.Allowed {
			record.allowed = false
		}
		if !record.allowed {
			record.level = LevelReject
		} else if candidate.Level > record.level {
			record.level = candidate.Level
		}
		record.reasons = mergeReasons(record.reasons, candidate.Reasons)
		if entities > record.entities {
			g.entities += entities - record.entities
			record.entities = entities
		}
	}
	g.cache[digest] = record
	return Verdict{
		Allowed: record.allowed,
		Level:   record.level,
		Reasons: cloneReasons(record.reasons),
		Digest:  digest,
	}, nil
}

func evaluateDoctype(d Doctype, pol Policy, allowExternal bool) Verdict {
	digest := d.Digest()
	if !d.Present {
		return Verdict{Allowed: true, Level: LevelNone, Reasons: []Reason{}, Digest: digest}
	}

	reasons := make([]Reason, 0, 4)
	add := func(code string, offset int) {
		for _, r := range reasons {
			if r.Code == code && r.Offset == offset {
				return
			}
		}
		if offset < 0 {
			offset = 0
		}
		reasons = append(reasons, Reason{Code: code, Offset: offset})
	}

	if d.Flags&FlagExternal != 0 && (!allowExternal || !pol.AllowExternalSubset) {
		add("external-subset", d.Offset)
	}
	if hasInternalSubset(d) && !pol.AllowInternalSubset {
		add("internal-subset", d.Offset)
	}
	if (d.Flags&FlagParam != 0 || d.ParamEntities > 0) && !pol.AllowParamEntities {
		offset := d.Offset
		if len(d.paramOffsets) > 0 {
			offset = d.paramOffsets[0]
		}
		add("param-entity", offset)
	}
	if d.Flags&FlagOverflow != 0 {
		offset := d.OverflowOffset
		if offset == 0 {
			offset = d.Offset
		}
		add("entity-budget", offset)
	}
	if pol.MaxEntities > 0 && d.Entities > pol.MaxEntities {
		offset := d.Offset
		if pol.MaxEntities < len(d.entityOffsets) {
			offset = d.entityOffsets[pol.MaxEntities]
		} else if d.OverflowOffset != 0 {
			offset = d.OverflowOffset
		}
		add("entity-budget", offset)
	}
	if pol.MaxDepth > 0 && d.Depth > pol.MaxDepth {
		offset := d.depthOffset
		if offset <= 0 {
			offset = d.Offset
		}
		add("nested-depth", offset)
	}

	sortReasons(reasons)
	allowed := len(reasons) == 0
	level := LevelInternal
	switch {
	case !allowed:
		level = LevelReject
	case d.ParamEntities > 0 || d.Flags&FlagParam != 0:
		level = LevelParam
	case d.Flags&FlagExternal != 0:
		level = LevelExternal
	}
	return Verdict{Allowed: allowed, Level: level, Reasons: reasons, Digest: digest}
}

func cloneReasons(in []Reason) []Reason {
	if len(in) == 0 {
		return []Reason{}
	}
	return append([]Reason(nil), in...)
}

func mergeReasons(a, b []Reason) []Reason {
	out := make([]Reason, 0, len(a)+len(b))
	seen := make(map[Reason]bool)
	for _, reason := range a {
		if !seen[reason] {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	for _, reason := range b {
		if !seen[reason] {
			seen[reason] = true
			out = append(out, reason)
		}
	}
	sortReasons(out)
	return out
}

func sortReasons(reasons []Reason) {
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].Code != reasons[j].Code {
			return reasons[i].Code < reasons[j].Code
		}
		return reasons[i].Offset < reasons[j].Offset
	})
}

// EntityBudget clamps a declaration to the supplied entity ceiling.
func (g *EntityGate) EntityBudget(d Doctype, max int) (Doctype, error) {
	if max <= 0 {
		return Doctype{}, ErrBadMax
	}
	if !d.Present || d.Entities <= max {
		return d, nil
	}
	d.Entities = max
	d.Flags |= FlagOverflow
	if max < len(d.entityOffsets) {
		d.OverflowOffset = d.entityOffsets[max]
	} else if d.OverflowOffset == 0 {
		d.OverflowOffset = d.Offset
	}
	if d.OverflowOffset < 0 {
		d.OverflowOffset = 0
	}
	return d, ErrEntityBudget
}

// Rewrite produces the sanitised doctype bytes.
func (g *EntityGate) Rewrite(d Doctype) ([]byte, error) {
	if !d.Present {
		return nil, ErrNoDoctype
	}
	if d.Name == "" {
		return nil, ErrBadDoctype
	}
	var b strings.Builder
	b.WriteString("<!DOCTYPE ")
	b.WriteString(d.Name)
	if len(d.generalDecls) > 0 {
		b.WriteString(" [")
		for _, decl := range d.generalDecls {
			b.WriteString(decl)
		}
		b.WriteString("]")
	}
	b.WriteString(">")
	return []byte(b.String()), nil
}

// Explain lists the reasons attached to one declaration.
func (g *EntityGate) Explain(d Doctype) ([]Reason, error) {
	g.mu.Lock()
	record, exists := g.cache[d.Digest()]
	if exists {
		record.reasons = cloneReasons(record.reasons)
	}
	g.mu.Unlock()

	reasons := make([]Reason, 0, 4)
	add := func(code string, offset int) {
		if offset < 0 {
			offset = 0
		}
		reasons = append(reasons, Reason{Code: code, Offset: offset})
	}
	if d.Present {
		if d.Flags&FlagExternal != 0 {
			add("external-subset", d.Offset)
		}
		if d.Flags&FlagParam != 0 || d.ParamEntities > 0 {
			offset := d.Offset
			if len(d.paramOffsets) > 0 {
				offset = d.paramOffsets[0]
			}
			add("param-entity", offset)
		}
		if d.Flags&FlagOverflow != 0 {
			offset := d.OverflowOffset
			if offset == 0 {
				offset = d.Offset
			}
			add("entity-budget", offset)
		}
		if d.Depth > 1 {
			offset := d.depthOffset
			if offset <= 0 {
				offset = d.Offset
			}
			add("nested-depth", offset)
		}
	}
	if exists {
		reasons = mergeReasons(reasons, record.reasons)
	} else {
		sortReasons(reasons)
	}
	return cloneReasons(reasons), nil
}

// Snapshot copies the gate state for later restoration.
func (g *EntityGate) Snapshot() (AuditState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	digests := make([]string, 0, len(g.cache))
	records := make(map[string]digestRecord, len(g.cache))
	rejects := 0
	for digest, record := range g.cache {
		digests = append(digests, digest)
		copyRecord := digestRecord{
			allowed:  record.allowed,
			level:    record.level,
			reasons:  cloneReasons(record.reasons),
			entities: record.entities,
		}
		records[digest] = copyRecord
		if !record.allowed {
			rejects++
		}
	}
	sort.Strings(digests)
	return AuditState{
		ExternalAllowed: g.cfg.allowExternal,
		Docs:            len(digests),
		Rejects:         rejects,
		Entities:        g.entities,
		Digests:         digests,
		records:         records,
	}, nil
}

// Restore replaces the gate state with a snapshot.
func (g *EntityGate) Restore(s AuditState) error {
	if s.Rejects < 0 || s.Docs < 0 || s.Entities < 0 {
		return ErrBadState
	}
	if s.Rejects > s.Docs || s.Docs != len(s.Digests) {
		return ErrBadState
	}

	digests := append([]string(nil), s.Digests...)
	sort.Strings(digests)
	cache := make(map[string]digestRecord, len(digests))

	if s.records != nil {
		if len(s.records) != s.Docs {
			return ErrBadState
		}
		rejects := 0
		entities := 0
		for _, digest := range digests {
			record, ok := s.records[digest]
			if !ok {
				return ErrBadState
			}
			cache[digest] = digestRecord{
				allowed:  record.allowed,
				level:    record.level,
				reasons:  cloneReasons(record.reasons),
				entities: record.entities,
			}
			if !record.allowed {
				rejects++
			}
			entities += record.entities
		}
		if rejects != s.Rejects || entities != s.Entities {
			return ErrBadState
		}
	} else {
		for index, digest := range digests {
			allowed := index >= s.Rejects
			level := LevelInternal
			if !allowed {
				level = LevelReject
			}
			cache[digest] = digestRecord{
				allowed: allowed,
				level:   level,
				reasons: []Reason{},
			}
		}
	}

	g.mu.Lock()
	g.cfg.allowExternal = s.ExternalAllowed
	g.cache = cache
	g.entities = s.Entities
	g.mu.Unlock()
	return nil
}

func hasPrefix(data []byte, prefix []byte) bool {
	if len(data) < len(prefix) {
		return false
	}
	for i := range prefix {
		if data[i] != prefix[i] {
			return false
		}
	}
	return true
}

func indexFrom(data []byte, start int, needle []byte) int {
	if start < 0 || start > len(data) {
		return -1
	}
	for i := start; i+len(needle) <= len(data); i++ {
		if hasPrefix(data[i:], needle) {
			return i
		}
	}
	return -1
}

func indexByteFrom(data []byte, start int, needle byte) int {
	if start < 0 || start > len(data) {
		return -1
	}
	for i := start; i < len(data); i++ {
		if data[i] == needle {
			return i
		}
	}
	return -1
}

func keywordAt(data []byte, i int, keyword string) bool {
	if i < 0 || i+len(keyword) > len(data) {
		return false
	}
	for k := 0; k < len(keyword); k++ {
		if data[i+k] != keyword[k] {
			return false
		}
	}
	if i+len(keyword) < len(data) {
		c := data[i+len(keyword)]
		if !isXMLSpace(c) && c != '>' && c != '[' && c != '"' && c != '\'' {
			return false
		}
	}
	return true
}

func parseName(data []byte, i int) (string, int, bool) {
	if i >= len(data) || !isNameStart(data[i]) {
		return "", i, false
	}
	start := i
	i++
	for i < len(data) && isNameChar(data[i]) {
		i++
	}
	return string(data[start:i]), i, true
}

func isXMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func isNameStart(c byte) bool {
	return c == '_' || c == ':' ||
		(c >= 'A' && c <= 'Z') ||
		(c >= 'a' && c <= 'z') ||
		c >= 0x80
}

func isNameChar(c byte) bool {
	return isNameStart(c) ||
		(c >= '0' && c <= '9') ||
		c == '-' || c == '.' || c == 0xb7
}

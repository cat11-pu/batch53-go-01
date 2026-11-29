package task

import (
	"errors"
	"fmt"
	"html"
	"strings"
	"sync"
	"unicode"
)

var (
	ErrDepthExceeded   = errors.New("template depth exceeded")
	ErrBytesExceeded   = errors.New("template bytes exceeded")
	ErrUnclosedAction  = errors.New("unclosed action")
	ErrUnknownKey      = errors.New("unknown template key")
	ErrUnsafeScheme    = errors.New("unsafe url scheme")
	ErrContextMismatch = errors.New("context mismatch")
)

type Kind int

const (
	KindText Kind = iota
	KindTag
	KindAttr
	KindAttrURL
	KindScript
	KindEscaped
)

const defaultMaxDepth = 8

type TemplateAction struct {
	Index int
	Kind  Kind
	Raw   string
	Body  string
	Key   string
}

type CompileState struct {
	Depth int
	Bytes int
	Nodes []TemplateAction
}

type Verdict struct {
	OK    bool
	Code  string
	Count int
}

type Option func(*Escaper)

type Escaper struct {
	maxDepth int
	mu       sync.Mutex
	state    CompileState
	cache    map[string]CompileState
}

func NewEscaper(opts ...Option) *Escaper {
	e := &Escaper{maxDepth: defaultMaxDepth, cache: make(map[string]CompileState)}
	for _, opt := range opts {
		if opt != nil {
			opt(e)
		}
	}
	return e
}

func WithMaxDepth(n int) Option {
	return func(e *Escaper) {
		e.maxDepth = n
	}
}

func (e *Escaper) Parse(src string) ([]TemplateAction, error) {
	acts, depth, err := parseSource(src, e.maxDepth)
	if err == nil {
		e.mu.Lock()
		e.state = CompileState{
			Depth: depth,
			Bytes: len(src),
			Nodes: cloneActions(acts),
		}
		e.mu.Unlock()
	}
	return acts, err
}

func (e *Escaper) Context(acts []TemplateAction) ([]TemplateAction, error) {
	out, err := contextActions(acts)
	if err == nil {
		e.mu.Lock()
		e.state.Nodes = cloneActions(out)
		e.mu.Unlock()
	}
	return out, err
}

func (e *Escaper) Escape(a TemplateAction, ctx Kind) (TemplateAction, error) {
	out := a

	switch ctx {
	case KindText, KindTag:
		out.Body = html.EscapeString(a.Raw)
	case KindAttr:
		out.Body = html.EscapeString(a.Raw)
	case KindAttrURL:
		if unsafeURL(a.Raw) {
			out.Body = ""
			return out, ErrUnsafeScheme
		}
		out.Body = percentEncodeURL(a.Raw)
	case KindScript:
		out.Body = escapeScript(a.Raw)
	case KindEscaped:
		if a.Body == "" {
			out.Body = a.Raw
		}
	default:
		return a, ErrContextMismatch
	}

	out.Kind = KindEscaped
	return out, nil
}

func (e *Escaper) Audit(acts []TemplateAction) (Verdict, error) {
	contextual, err := contextActions(acts)
	if err != nil {
		return Verdict{}, err
	}

	count := 0
	for i, a := range contextual {
		if i < len(acts) && acts[i].Kind == KindScript {
			a.Kind = KindScript
		}
		if a.Kind == KindEscaped || a.Key == "" {
			continue
		}
		if a.Kind == KindScript {
			count++
		}
	}
	if count > 0 {
		return Verdict{OK: false, Code: "unescaped-script", Count: count}, nil
	}
	return Verdict{OK: true, Count: 0}, nil
}

func (e *Escaper) Render(acts []TemplateAction, data map[string]any) (string, error) {
	var out strings.Builder
	for _, a := range acts {
		var chunk string
		if a.Key == "" {
			chunk = a.Raw
		} else {
			value, ok := data[a.Key]
			if !ok {
				return out.String(), ErrUnknownKey
			}
			rendered, err := e.Escape(TemplateAction{
				Index: a.Index,
				Kind:  a.Kind,
				Raw:   fmt.Sprint(value),
				Key:   a.Key,
			}, a.Kind)
			if err != nil {
				return out.String(), err
			}
			chunk = rendered.Body
		}

		if out.Len()+len(chunk) > maxRenderBytes {
			return out.String(), ErrBytesExceeded
		}
		out.WriteString(chunk)
	}
	return out.String(), nil
}

func (e *Escaper) Snapshot() (CompileState, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneState(e.state), nil
}

func (e *Escaper) Restore(s CompileState) error {
	if s.Depth < 0 || s.Bytes < 0 {
		return ErrContextMismatch
	}
	e.mu.Lock()
	e.state = cloneState(s)
	e.mu.Unlock()
	return nil
}

func (e *Escaper) Compile(key, src string) ([]TemplateAction, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if cached, ok := e.cache[key]; ok {
		if _, err := contextActions(cached.Nodes); err != nil {
			return nil, err
		}
		e.state = cloneState(cached)
		return cloneActions(cached.Nodes), nil
	}

	acts, depth, err := parseSource(src, e.maxDepth)
	if err != nil {
		return acts, err
	}
	acts, err = contextActions(acts)
	if err != nil {
		return acts, err
	}

	state := CompileState{
		Depth: depth,
		Bytes: len(src),
		Nodes: cloneActions(acts),
	}
	e.cache[key] = cloneState(state)
	e.state = cloneState(state)
	return cloneActions(acts), nil
}

func (e *Escaper) Cached(key string) (CompileState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	state, ok := e.cache[key]
	if !ok {
		return CompileState{}, false
	}
	return cloneState(state), true
}

func (e *Escaper) KindString(k Kind) string {
	switch k {
	case KindText:
		return "text"
	case KindTag:
		return "tag"
	case KindAttr:
		return "attr"
	case KindAttrURL:
		return "attr-url"
	case KindScript:
		return "script"
	case KindEscaped:
		return "escaped"
	default:
		return "unknown"
	}
}

const maxRenderBytes = 8192

type actionBuilder struct {
	acts []TemplateAction
}

func (b *actionBuilder) add(raw string, kind Kind, key string) {
	b.acts = append(b.acts, TemplateAction{
		Index: len(b.acts),
		Kind:  kind,
		Raw:   raw,
		Key:   key,
	})
}

func parseSource(src string, maxDepth int) ([]TemplateAction, int, error) {
	var b actionBuilder
	depth := 0
	maxSeen := 0
	stack := make([]string, 0, 8)
	inScript := false
	i := 0

	for i < len(src) {
		if inScript {
			closeAt := findScriptClose(src, i)
			if closeAt < 0 {
				if err := appendTextLike(&b, src[i:], KindText); err != nil {
					return b.acts, maxSeen, err
				}
				break
			}
			if err := appendTextLike(&b, src[i:closeAt], KindText); err != nil {
				return b.acts, maxSeen, err
			}
			tagEnd := findTagEnd(src, closeAt)
			if tagEnd < 0 {
				if err := appendTextLike(&b, src[closeAt:], KindText); err != nil {
					return b.acts, maxSeen, err
				}
				break
			}
			tag := src[closeAt:tagEnd]
			info := inspectTag(tag)
			if err := appendTextLike(&b, tag, KindTag); err != nil {
				return b.acts, maxSeen, err
			}
			if info.name == "script" {
				depth, stack = closeTag(depth, stack, info.name)
				inScript = false
			}
			i = tagEnd
			continue
		}

		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				if err := appendTextLike(&b, src[i:], KindText); err != nil {
					return b.acts, maxSeen, err
				}
				i = len(src)
				continue
			}
			end += i + 4 + 3
			if err := appendTextLike(&b, src[i:end], KindText); err != nil {
				return b.acts, maxSeen, err
			}
			i = end
		case strings.HasPrefix(src[i:], "{{"):
			raw, key, next, ok := parseAction(src, i)
			if !ok {
				return b.acts, maxSeen, ErrUnclosedAction
			}
			b.add(raw, KindText, key)
			i = next
		case src[i] == '<' && isTagStart(src, i):
			tagEnd := findTagEnd(src, i)
			if tagEnd < 0 {
				if err := appendTextLike(&b, src[i:], KindText); err != nil {
					return b.acts, maxSeen, err
				}
				i = len(src)
				continue
			}
			tag := src[i:tagEnd]
			info := inspectTag(tag)
			if !info.closing && !info.selfClosing && !info.void {
				if depth+1 > maxDepth {
					return b.acts, maxSeen, ErrDepthExceeded
				}
			}
			if err := appendTextLike(&b, tag, KindTag); err != nil {
				return b.acts, maxSeen, err
			}
			if info.closing {
				depth, stack = closeTag(depth, stack, info.name)
			} else if !info.selfClosing && !info.void {
				stack = append(stack, info.name)
				depth++
				if depth > maxSeen {
					maxSeen = depth
				}
			}
			if !info.closing && info.name == "script" && !info.selfClosing && !info.void {
				inScript = true
			}
			i = tagEnd
		default:
			start := i
			for i < len(src) {
				if i > start && (strings.HasPrefix(src[i:], "<!--") ||
					strings.HasPrefix(src[i:], "{{") ||
					(src[i] == '<' && isTagStart(src, i))) {
					break
				}
				i++
			}
			if err := appendTextLike(&b, src[start:i], KindText); err != nil {
				return b.acts, maxSeen, err
			}
		}
	}

	return b.acts, maxSeen, nil
}

func (b *actionBuilder) addTextLike(text string, kind Kind) {
	if text != "" {
		b.add(text, kind, "")
	}
}

func appendTextLike(b *actionBuilder, text string, kind Kind) error {
	for len(text) > 0 {
		start := strings.Index(text, "{{")
		if start < 0 {
			b.addTextLike(text, kind)
			return nil
		}
		if start > 0 {
			b.addTextLike(text[:start], kind)
		}
		raw, key, next, ok := parseAction(text, start)
		if !ok {
			return ErrUnclosedAction
		}
		b.add(raw, kind, key)
		text = text[next:]
	}
	return nil
}

func parseAction(src string, start int) (raw, key string, next int, ok bool) {
	if start+2 > len(src) || src[start:start+2] != "{{" {
		return "", "", start, false
	}
	rel := strings.Index(src[start+2:], "}}")
	if rel < 0 {
		return "", "", len(src), false
	}
	end := start + 2 + rel
	raw = src[start : end+2]
	key = strings.TrimSpace(src[start+2 : end])
	return raw, key, end + 2, true
}

func findTagEnd(src string, start int) int {
	var quote byte
	for i := start + 1; i < len(src); {
		if quote == 0 && strings.HasPrefix(src[i:], "{{") {
			if _, _, next, ok := parseAction(src, i); ok {
				i = next
				continue
			}
		}
		c := src[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			i++
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '>':
			return i + 1
		}
		i++
	}
	return -1
}

func isTagStart(src string, i int) bool {
	j := i + 1
	if j >= len(src) {
		return false
	}
	if src[j] == '/' {
		j++
		if j >= len(src) {
			return false
		}
	}
	if src[j] == '!' || src[j] == '?' {
		return true
	}
	return isASCIILetter(src[j])
}

type tagInfo struct {
	name        string
	closing     bool
	selfClosing bool
	void        bool
}

func inspectTag(tag string) tagInfo {
	info := tagInfo{}
	if len(tag) < 2 {
		return info
	}
	body := tag[1:]
	if strings.HasSuffix(body, ">") {
		body = body[:len(body)-1]
	}
	body = strings.TrimSpace(body)
	if strings.HasPrefix(body, "/") {
		info.closing = true
		body = strings.TrimSpace(body[1:])
	}
	if strings.HasSuffix(body, "/") {
		info.selfClosing = true
		body = strings.TrimSpace(body[:len(body)-1])
	}
	if body == "" {
		return info
	}
	if body[0] == '!' || body[0] == '?' {
		return info
	}
	end := 0
	for end < len(body) {
		c := body[end]
		if isHTMLSpace(c) || c == '/' || c == '>' {
			break
		}
		end++
	}
	info.name = strings.ToLower(body[:end])
	info.void = voidElements[info.name]
	return info
}

var voidElements = map[string]bool{
	"area":   true,
	"base":   true,
	"br":     true,
	"col":    true,
	"embed":  true,
	"hr":     true,
	"img":    true,
	"input":  true,
	"link":   true,
	"meta":   true,
	"param":  true,
	"source": true,
	"track":  true,
	"wbr":    true,
}

func closeTag(depth int, stack []string, name string) (int, []string) {
	if depth == 0 {
		return depth, stack
	}
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == name {
			stack = stack[:i]
			return len(stack), stack
		}
	}
	return depth, stack
}

func findScriptClose(src string, start int) int {
	for i := start; i < len(src); {
		if strings.HasPrefix(src[i:], "{{") {
			if _, _, next, ok := parseAction(src, i); ok {
				i = next
				continue
			}
		}
		if i+8 > len(src) {
			return -1
		}
		if src[i] != '<' || src[i+1] != '/' || !strings.EqualFold(src[i+2:i+8], "script") {
			i++
			continue
		}
		j := i + 8
		if j == len(src) || isHTMLSpace(src[j]) || src[j] == '>' || src[j] == '/' {
			return i
		}
		i++
	}
	return -1
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isHTMLSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f':
		return true
	default:
		return false
	}
}

type contextState struct {
	inComment  bool
	inScript   bool
	inTag      bool
	closing    bool
	name       strings.Builder
	nameDone   bool
	attr       strings.Builder
	expectVal  bool
	value      bool
	quote      byte
	selfClosed bool
}

func (s *contextState) kind() Kind {
	switch {
	case s.inComment:
		return KindText
	case s.inScript:
		return KindScript
	case s.inTag:
		if s.quote != 0 || s.value || s.expectVal {
			return KindAttr
		}
		return KindTag
	default:
		return KindText
	}
}

func (s *contextState) resetTag() {
	s.inTag = false
	s.closing = false
	s.name.Reset()
	s.nameDone = false
	s.attr.Reset()
	s.expectVal = false
	s.value = false
	s.quote = 0
	s.selfClosed = false
}

func (s *contextState) stepTag(src string, i *int) {
	c := src[*i]
	if s.quote != 0 {
		if c == s.quote {
			s.quote = 0
		}
		*i++
		return
	}

	switch c {
	case '\'', '"':
		s.quote = c
		s.value = true
		*i++
		return
	case '>':
		closing := s.closing
		name := strings.ToLower(s.name.String())
		selfClosed := s.selfClosed
		s.resetTag()
		if !closing && name == "script" && !selfClosed {
			s.inScript = true
		}
		*i++
		return
	case '=':
		if !s.nameDone && s.name.Len() > 0 {
			s.nameDone = true
		}
		s.expectVal = true
		s.value = false
		s.attr.Reset()
		*i++
		return
	case '/':
		if *i+1 < len(src) && src[*i+1] == '>' {
			s.selfClosed = true
			*i++
			return
		}
	}

	if isHTMLSpace(c) {
		if s.value && !s.expectVal {
			s.value = false
			s.attr.Reset()
		}
		if !s.nameDone && s.name.Len() > 0 {
			s.nameDone = true
		}
		if s.attr.Len() > 0 && !s.expectVal {
			s.attr.Reset()
		}
		*i++
		return
	}

	if s.expectVal {
		s.expectVal = false
		s.value = true
		*i++
		return
	}
	if s.value {
		*i++
		return
	}
	if !s.nameDone {
		if s.name.Len() == 0 && c == '/' {
			s.closing = true
			*i++
			return
		}
		s.name.WriteByte(c)
		*i++
		return
	}

	s.attr.WriteByte(c)
	*i++
}

func contextActions(acts []TemplateAction) ([]TemplateAction, error) {
	out := cloneActions(acts)
	if len(acts) == 0 {
		return out, nil
	}

	var source strings.Builder
	offsets := make([]int, len(acts))
	for i, a := range acts {
		offsets[i] = source.Len()
		source.WriteString(a.Raw)
	}
	src := source.String()

	type span struct {
		action int
		length int
	}
	starts := make(map[int]span)
	for i, a := range acts {
		isAction := a.Key != "" || (strings.HasPrefix(a.Raw, "{{") && strings.HasSuffix(a.Raw, "}}"))
		if !isAction {
			continue
		}
		if _, exists := starts[offsets[i]]; exists {
			continue
		}
		starts[offsets[i]] = span{action: i, length: len(a.Raw)}
	}

	var state contextState
	for i := 0; i < len(src); {
		if sp, ok := starts[i]; ok {
			if out[sp.action].Kind != KindEscaped {
				out[sp.action].Kind = state.kind()
			}
			if state.inTag && state.expectVal {
				state.expectVal = false
				state.value = true
			}
			if sp.length == 0 {
				i++
			} else {
				i += sp.length
			}
			continue
		}

		switch {
		case state.inComment:
			if strings.HasPrefix(src[i:], "-->") {
				state.inComment = false
				i += 3
			} else {
				i++
			}
		case state.inScript:
			if isScriptCloseAt(src, i) {
				state.inScript = false
			} else {
				i++
			}
		case state.inTag:
			state.stepTag(src, &i)
		default:
			if strings.HasPrefix(src[i:], "<!--") {
				state.inComment = true
				i += 4
			} else if src[i] == '<' && isTagStart(src, i) && findTagEnd(src, i) >= 0 {
				state.inTag = true
				i++
			} else {
				i++
			}
		}
	}

	return out, nil
}

func isScriptCloseAt(src string, i int) bool {
	return findScriptClose(src, i) == i
}

func unsafeURL(value string) bool {
	value = html.UnescapeString(value)
	var normalized strings.Builder
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) {
			continue
		}
		normalized.WriteRune(unicode.ToLower(r))
	}
	lower := normalized.String()
	return strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:")
}

func percentEncodeURL(value string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	out.Grow(len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' || c == '/' {
			out.WriteByte(c)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hex[c>>4])
		out.WriteByte(hex[c&0x0f])
	}
	return out.String()
}

func escapeScript(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '<':
			out.WriteString(`\x3c`)
		case '>':
			out.WriteString(`\x3e`)
		case '&':
			out.WriteString(`\x26`)
		default:
			out.WriteByte(value[i])
		}
	}
	return out.String()
}

func cloneActions(actions []TemplateAction) []TemplateAction {
	if actions == nil {
		return nil
	}
	out := make([]TemplateAction, len(actions))
	copy(out, actions)
	return out
}

func cloneState(state CompileState) CompileState {
	state.Nodes = cloneActions(state.Nodes)
	return state
}

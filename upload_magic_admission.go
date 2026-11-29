package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	ErrEmptyHead          = errors.New("empty head")
	ErrHeadTooLarge       = errors.New("head too large")
	ErrBadMime            = errors.New("bad mime declaration")
	ErrNoDigest           = errors.New("missing content digest")
	ErrTypeMismatch       = errors.New("declared type does not match content")
	ErrPolymorphic        = errors.New("polymorphic file")
	ErrExecutableRejected = errors.New("executable format rejected")
	ErrBlockedFamily      = errors.New("blocked file family")
	ErrNotAllowed         = errors.New("declared type not allowed")
	ErrTooLarge           = errors.New("upload too large")
	ErrQuarantineFull     = errors.New("quarantine full")
	ErrStaleState         = errors.New("stale quarantine state")
)

// Family is the content family detected from the leading bytes.
type Family string

const (
	FamilyPNG        Family = "png"
	FamilyJPEG       Family = "jpeg"
	FamilyGIF        Family = "gif"
	FamilyPDF        Family = "pdf"
	FamilyZIP        Family = "zip"
	FamilyOOXML      Family = "ooxml"
	FamilyUTF16      Family = "utf16"
	FamilyBinary     Family = "binary"
	FamilyExecutable Family = "executable"
)

const (
	defaultMaxBytes     int64 = 64 << 20
	defaultMaxHeadBytes       = 1 << 20
	defaultMaxEntries         = 4096
)

var (
	pngMagic  = []byte("\x89PNG\r\n\x1a\n")
	jpegMagic = []byte{0xff, 0xd8, 0xff}
	gif87a    = []byte("GIF87a")
	gif89a    = []byte("GIF89a")
	pdfMagic  = []byte("%PDF-")
	zipMagic  = []byte("PK")

	elfMagic       = []byte("\x7fELF")
	machoMagicBE32 = []byte{0xfe, 0xed, 0xfa, 0xce}
	machoMagicBE64 = []byte{0xfe, 0xed, 0xfa, 0xcf}
	machoMagicLE32 = []byte{0xce, 0xfa, 0xed, 0xfe}
	machoMagicLE64 = []byte{0xcf, 0xfa, 0xed, 0xfe}
	machoFatMagic  = []byte{0xca, 0xfe, 0xba, 0xbe}
	shebangMagic   = []byte("#!")

	utf16LEBOM = []byte{0xff, 0xfe}
	utf16BEBOM = []byte{0xfe, 0xff}

	ooxmlMarkers = [][]byte{
		[]byte("[Content_Types].xml"),
		[]byte("_rels/.rels"),
		[]byte("word/"),
		[]byte("xl/"),
		[]byte("ppt/"),
	}
)

// SniffedUpload is what the gate knows about one upload.
type SniffedUpload struct {
	Family      Family
	Declared    string
	Digest      string
	Size        int64
	Polymorphic bool
	Generation  uint64
}

// Policy is the admission rule applied to one upload.
type Policy struct {
	Allowed  []string
	Blocked  []Family
	MaxBytes int64
}

// Verdict reports the admission decision for one upload.
type Verdict struct {
	Allowed bool
	Reason  string
	Path    string
}

// QuarantineEntry is one file parked in the quarantine area.
type QuarantineEntry struct {
	Digest string
	Path   string
	Family Family
}

// QuarantineState is a point-in-time copy of the quarantine area.
type QuarantineState struct {
	Generation uint64
	Entries    []QuarantineEntry
}

// Option configures a Gate.
type Option func(*gateConfig)

type gateConfig struct {
	maxBytes     int64
	maxHeadBytes int
	maxEntries   int
}

// Gate sniffs uploads, compares them with their declared type and quarantines rejects.
type Gate struct {
	cfg gateConfig

	mu         sync.Mutex
	entries    map[string]QuarantineEntry
	generation uint64
}

// NewGate builds a gate with the supplied options applied.
func NewGate(opts ...Option) *Gate {
	cfg := gateConfig{
		maxBytes:     defaultMaxBytes,
		maxHeadBytes: defaultMaxHeadBytes,
		maxEntries:   defaultMaxEntries,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Gate{
		cfg:     cfg,
		entries: make(map[string]QuarantineEntry),
	}
}

// WithMaxBytes bounds the total bytes accepted for one upload.
func WithMaxBytes(n int64) Option {
	return func(c *gateConfig) {
		c.maxBytes = n
	}
}

// WithMaxHeadBytes bounds how many leading bytes are inspected at once.
func WithMaxHeadBytes(n int) Option {
	return func(c *gateConfig) {
		c.maxHeadBytes = n
	}
}

// WithMaxEntries bounds how many entries the quarantine area may hold.
func WithMaxEntries(n int) Option {
	return func(c *gateConfig) {
		c.maxEntries = n
	}
}

// Sniff detects the content family from the leading bytes.
func (g *Gate) Sniff(head []byte) (SniffedUpload, error) {
	if len(head) == 0 {
		return SniffedUpload{}, ErrEmptyHead
	}
	if g.cfg.maxHeadBytes <= 0 || len(head) > g.cfg.maxHeadBytes {
		return SniffedUpload{}, ErrHeadTooLarge
	}

	family := detectFamily(head)
	return SniffedUpload{
		Family:      family,
		Digest:      digestBytes(head),
		Size:        int64(len(head)),
		Polymorphic: hasPolymorphicMagic(head, family),
	}, nil
}

// Declare attaches the client declared MIME type to an upload.
func (g *Gate) Declare(u SniffedUpload, mime string) (SniffedUpload, error) {
	declared, ok := normalizeMime(mime)
	if !ok {
		return SniffedUpload{}, ErrBadMime
	}
	u.Declared = declared
	return u, nil
}

// Admit decides whether an upload may enter storage.
func (g *Gate) Admit(u SniffedUpload, pol Policy) (Verdict, error) {
	verdict := Verdict{}
	if u.Family == FamilyExecutable {
		verdict.Reason = ErrExecutableRejected.Error()
		return verdict, ErrExecutableRejected
	}
	if u.Polymorphic {
		verdict.Reason = ErrPolymorphic.Error()
		return verdict, ErrPolymorphic
	}

	limit := g.cfg.maxBytes
	if limit < 0 {
		limit = 0
	}
	if pol.MaxBytes > 0 && pol.MaxBytes < limit {
		limit = pol.MaxBytes
	}
	if u.Size > limit {
		verdict.Reason = ErrTooLarge.Error()
		path, err := g.Quarantine(u)
		verdict.Path = path
		if err != nil {
			return verdict, errors.Join(ErrTooLarge, err)
		}
		return verdict, ErrTooLarge
	}

	declared, ok := normalizeMime(u.Declared)
	if !ok {
		verdict.Reason = ErrBadMime.Error()
		return verdict, ErrBadMime
	}
	if declared != "application/octet-stream" && !familyMatchesMime(u.Family, declared) {
		verdict.Reason = ErrTypeMismatch.Error()
		return verdict, ErrTypeMismatch
	}
	for _, blocked := range pol.Blocked {
		if blocked == u.Family {
			verdict.Reason = ErrBlockedFamily.Error()
			return verdict, ErrBlockedFamily
		}
	}

	actual := declared
	if declared == "application/octet-stream" {
		actual = derivedMime(u.Family)
	}
	if !mimeAllowed(actual, pol.Allowed) {
		verdict.Reason = ErrNotAllowed.Error()
		return verdict, ErrNotAllowed
	}

	verdict.Allowed = true
	verdict.Reason = "allowed"
	return verdict, nil
}

// Rescan re-reads a full upload and recomputes family, size and digest.
func (g *Gate) Rescan(r io.Reader, u SniffedUpload) (SniffedUpload, error) {
	if r == nil {
		return SniffedUpload{}, ErrEmptyHead
	}

	limit := g.cfg.maxBytes
	if limit < 0 {
		limit = 0
	}
	readLimit := limit + 1
	if readLimit <= 0 {
		readLimit = limit
	}

	data, err := io.ReadAll(io.LimitReader(r, readLimit))
	if err != nil {
		return SniffedUpload{}, err
	}
	if int64(len(data)) > limit {
		return SniffedUpload{}, ErrTooLarge
	}
	if len(data) == 0 {
		return SniffedUpload{}, ErrEmptyHead
	}

	headLen := len(data)
	if g.cfg.maxHeadBytes <= 0 {
		return SniffedUpload{}, ErrHeadTooLarge
	}
	if headLen > g.cfg.maxHeadBytes {
		headLen = g.cfg.maxHeadBytes
	}
	head := data[:headLen]
	family := detectFamily(head)

	u.Family = family
	u.Digest = digestBytes(data)
	u.Size = int64(len(data))
	u.Polymorphic = hasPolymorphicMagic(head, family)
	return u, nil
}

// Quarantine parks an upload and returns its quarantine path.
func (g *Gate) Quarantine(u SniffedUpload) (string, error) {
	if u.Digest == "" {
		return "", ErrNoDigest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if entry, ok := g.entries[u.Digest]; ok {
		return entry.Path, nil
	}
	maxEntries := g.cfg.maxEntries
	if maxEntries < 0 {
		maxEntries = 0
	}
	if len(g.entries) >= maxEntries {
		return "", ErrQuarantineFull
	}

	entry := QuarantineEntry{
		Digest: u.Digest,
		Path:   "quarantine/" + u.Digest,
		Family: u.Family,
	}
	g.entries[entry.Digest] = entry
	g.generation++
	return entry.Path, nil
}

// Entries reports how many files sit in quarantine.
func (g *Gate) Entries() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.entries)
}

// Snapshot copies the quarantine area.
func (g *Gate) Snapshot() (QuarantineState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := QuarantineState{
		Generation: g.generation,
		Entries:    make([]QuarantineEntry, 0, len(g.entries)),
	}
	for _, entry := range g.entries {
		state.Entries = append(state.Entries, entry)
	}
	sort.Slice(state.Entries, func(i, j int) bool {
		return state.Entries[i].Digest < state.Entries[j].Digest
	})
	return state, nil
}

// Restore replaces the quarantine area with a previous snapshot.
func (g *Gate) Restore(st QuarantineState) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if st.Generation > g.generation {
		return ErrStaleState
	}
	maxEntries := g.cfg.maxEntries
	if maxEntries < 0 {
		maxEntries = 0
	}
	if len(st.Entries) > maxEntries {
		return ErrQuarantineFull
	}

	entries := make(map[string]QuarantineEntry, len(st.Entries))
	for _, entry := range st.Entries {
		if entry.Digest == "" {
			return ErrNoDigest
		}
		entries[entry.Digest] = entry
	}

	g.entries = entries
	g.generation = st.Generation
	return nil
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func detectFamily(head []byte) Family {
	switch {
	case bytes.HasPrefix(head, pngMagic):
		return FamilyPNG
	case isJPEG(head):
		return FamilyJPEG
	case bytes.HasPrefix(head, gif87a), bytes.HasPrefix(head, gif89a):
		return FamilyGIF
	case bytes.HasPrefix(head, pdfMagic):
		return FamilyPDF
	case bytes.HasPrefix(head, zipMagic):
		if hasOOXMLMarker(head) {
			return FamilyOOXML
		}
		return FamilyZIP
	case isExecutable(head):
		return FamilyExecutable
	case isUTF16(head):
		return FamilyUTF16
	default:
		return FamilyBinary
	}
}

func isJPEG(head []byte) bool {
	return len(head) >= 3 &&
		head[0] == jpegMagic[0] &&
		head[1] == jpegMagic[1] &&
		head[2] == jpegMagic[2]
}

func isExecutable(head []byte) bool {
	return bytes.HasPrefix(head, []byte("MZ")) ||
		bytes.HasPrefix(head, elfMagic) ||
		bytes.HasPrefix(head, machoMagicBE32) ||
		bytes.HasPrefix(head, machoMagicBE64) ||
		bytes.HasPrefix(head, machoMagicLE32) ||
		bytes.HasPrefix(head, machoMagicLE64) ||
		bytes.HasPrefix(head, machoFatMagic) ||
		bytes.HasPrefix(head, shebangMagic)
}

func isUTF16(head []byte) bool {
	if bytes.HasPrefix(head, utf16LEBOM) || bytes.HasPrefix(head, utf16BEBOM) {
		return true
	}
	if len(head) > 0 && head[0] == 0 {
		return true
	}
	return looksLikeUTF16Text(head)
}

func looksLikeUTF16Text(head []byte) bool {
	if len(head) < 4 {
		return false
	}

	evenZero, oddZero := 0, 0
	evenPrintable, oddPrintable := 0, 0
	limit := len(head)
	if limit > 256 {
		limit = 256
	}
	for i := 0; i < limit; i++ {
		if head[i] == 0 {
			if i%2 == 0 {
				evenZero++
			} else {
				oddZero++
			}
			continue
		}
		if isPrintableASCII(head[i]) {
			if i%2 == 0 {
				evenPrintable++
			} else {
				oddPrintable++
			}
		}
	}

	pairs := limit / 2
	if pairs == 0 {
		return false
	}
	return (oddZero*2 >= pairs && evenPrintable*2 >= pairs) ||
		(evenZero*2 >= pairs && oddPrintable*2 >= pairs)
}

func isPrintableASCII(b byte) bool {
	return b == '\t' || b == '\n' || b == '\r' || (b >= 0x20 && b <= 0x7e)
}

func hasOOXMLMarker(head []byte) bool {
	for _, marker := range ooxmlMarkers {
		if bytes.Contains(head, marker) {
			return true
		}
	}
	return false
}

func hasPolymorphicMagic(head []byte, primary Family) bool {
	if primary != FamilyBinary {
		for i := 1; i < len(head); i++ {
			if family, _ := magicAt(head, i); family != "" && family != primary {
				return true
			}
		}
		return false
	}

	first := Family("")
	for i := 0; i < len(head); i++ {
		family, _ := magicAt(head, i)
		if family == "" {
			continue
		}
		if first == "" {
			first = family
			continue
		}
		if family != first {
			return true
		}
	}
	return false
}

func magicAt(head []byte, offset int) (Family, int) {
	if offset < 0 || offset >= len(head) {
		return "", 0
	}
	tail := head[offset:]

	switch {
	case bytes.HasPrefix(tail, pngMagic):
		return FamilyPNG, len(pngMagic)
	case isJPEG(tail):
		return FamilyJPEG, len(jpegMagic)
	case bytes.HasPrefix(tail, gif87a), bytes.HasPrefix(tail, gif89a):
		return FamilyGIF, len(gif87a)
	case bytes.HasPrefix(tail, pdfMagic):
		return FamilyPDF, len(pdfMagic)
	case bytes.HasPrefix(tail, zipMagic):
		if hasOOXMLMarker(head) {
			return FamilyOOXML, len(zipMagic)
		}
		return FamilyZIP, len(zipMagic)
	case isExecutable(tail):
		return FamilyExecutable, 2
	case bytes.HasPrefix(tail, utf16LEBOM), bytes.HasPrefix(tail, utf16BEBOM):
		return FamilyUTF16, 2
	default:
		return "", 0
	}
}

func normalizeMime(value string) (string, bool) {
	if i := strings.IndexByte(value, ';'); i >= 0 {
		value = value[:i]
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", false
	}
	slash := strings.IndexByte(value, '/')
	if slash <= 0 || slash == len(value)-1 {
		return "", false
	}
	return value, true
}

func familyMatchesMime(family Family, mime string) bool {
	switch family {
	case FamilyPNG:
		return mime == "image/png" || mime == "image/apng"
	case FamilyJPEG:
		return mime == "image/jpeg" || mime == "image/jpg" || mime == "image/pjpeg"
	case FamilyGIF:
		return mime == "image/gif"
	case FamilyPDF:
		return mime == "application/pdf"
	case FamilyZIP:
		return mime == "application/zip" || mime == "application/x-zip-compressed"
	case FamilyOOXML:
		return strings.HasPrefix(mime, "application/vnd.openxmlformats-officedocument.") ||
			mime == "application/vnd.ms-word.document.macroenabled.12" ||
			mime == "application/vnd.ms-word.template.macroenabled.12" ||
			mime == "application/vnd.ms-excel.sheet.macroenabled.12" ||
			mime == "application/vnd.ms-excel.template.macroenabled.12" ||
			mime == "application/vnd.ms-powerpoint.presentation.macroenabled.12" ||
			mime == "application/vnd.ms-powerpoint.slideshow.macroenabled.12"
	case FamilyUTF16:
		return strings.HasPrefix(mime, "text/") ||
			mime == "application/json" ||
			mime == "application/xml" ||
			strings.HasSuffix(mime, "+xml") ||
			strings.HasSuffix(mime, "+json")
	case FamilyBinary:
		return mime == "application/octet-stream"
	case FamilyExecutable:
		return true
	default:
		return false
	}
}

func derivedMime(family Family) string {
	switch family {
	case FamilyPNG:
		return "image/png"
	case FamilyJPEG:
		return "image/jpeg"
	case FamilyGIF:
		return "image/gif"
	case FamilyPDF:
		return "application/pdf"
	case FamilyZIP:
		return "application/zip"
	case FamilyOOXML:
		return "application/vnd.openxmlformats-officedocument"
	case FamilyUTF16:
		return "text/plain"
	case FamilyBinary:
		return "application/octet-stream"
	case FamilyExecutable:
		return "application/x-executable"
	default:
		return ""
	}
}

func mimeAllowed(actual string, allowed []string) bool {
	for _, candidate := range allowed {
		normalized, ok := normalizeMime(candidate)
		if ok && normalized == actual {
			return true
		}
	}
	return false
}

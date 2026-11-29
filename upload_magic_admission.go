package task

import (
	"errors"
	"io"
)

var (
	errNotImplemented = errors.New("not implemented")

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
}

// NewGate builds a gate with the supplied options applied.
func NewGate(opts ...Option) *Gate {
	return &Gate{}
}

// WithMaxBytes bounds the total bytes accepted for one upload.
func WithMaxBytes(n int64) Option {
	return func(c *gateConfig) {}
}

// WithMaxHeadBytes bounds how many leading bytes are inspected at once.
func WithMaxHeadBytes(n int) Option {
	return func(c *gateConfig) {}
}

// WithMaxEntries bounds how many entries the quarantine area may hold.
func WithMaxEntries(n int) Option {
	return func(c *gateConfig) {}
}

// Sniff detects the content family from the leading bytes.
func (g *Gate) Sniff(head []byte) (SniffedUpload, error) {
	return SniffedUpload{}, errNotImplemented
}

// Declare attaches the client declared MIME type to an upload.
func (g *Gate) Declare(u SniffedUpload, mime string) (SniffedUpload, error) {
	return SniffedUpload{}, errNotImplemented
}

// Admit decides whether an upload may enter storage.
func (g *Gate) Admit(u SniffedUpload, pol Policy) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Rescan re-reads a full upload and recomputes family, size and digest.
func (g *Gate) Rescan(r io.Reader, u SniffedUpload) (SniffedUpload, error) {
	return SniffedUpload{}, errNotImplemented
}

// Quarantine parks an upload and returns its quarantine path.
func (g *Gate) Quarantine(u SniffedUpload) (string, error) {
	return "", errNotImplemented
}

// Entries reports how many files sit in quarantine.
func (g *Gate) Entries() int {
	return 0
}

// Snapshot copies the quarantine area.
func (g *Gate) Snapshot() (QuarantineState, error) {
	return QuarantineState{}, errNotImplemented
}

// Restore replaces the quarantine area with a previous snapshot.
func (g *Gate) Restore(st QuarantineState) error {
	return errNotImplemented
}

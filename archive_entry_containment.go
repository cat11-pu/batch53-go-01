package task

import (
	"errors"
	"io"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidEntry   = errors.New("invalid archive entry")
	ErrEscapesRoot    = errors.New("entry escapes root")
	ErrAbsoluteName   = errors.New("absolute entry name")
	ErrDuplicateEntry = errors.New("duplicate entry name")
	ErrEntryLimit     = errors.New("entry limit exceeded")
	ErrBytesExceeded  = errors.New("extract bytes exceeded")
	ErrStateCorrupt   = errors.New("extract state corrupt")
)

const (
	defaultMaxEntries    = 256
	defaultMaxEntryBytes = 8 << 20
	defaultMaxTotalBytes = 64 << 20
)

type ArchiveEntry struct {
	Index      int
	Name       string
	Kind       string
	Size       int64
	LinkTarget string
}

type Verdict struct {
	OK   bool
	Code string
	Path string
}

type Stats struct {
	Entries int
	Bytes   int64
	Partial bool
}

type ExtractState struct {
	Entries int
	Bytes   int64
	Order   []int
}

type Option func(*Extractor)

type Extractor struct {
	maxEntries    int
	maxEntryBytes int64
	maxTotalBytes int64
	mu            sync.Mutex
	st            ExtractState
	seen          map[string]int
}

func NewExtractor(opts ...Option) *Extractor {
	x := &Extractor{
		maxEntries:    defaultMaxEntries,
		maxEntryBytes: defaultMaxEntryBytes,
		maxTotalBytes: defaultMaxTotalBytes,
		seen:          make(map[string]int),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(x)
		}
	}
	return x
}

func WithMaxEntries(n int) Option {
	return func(x *Extractor) {
		x.maxEntries = n
	}
}

func WithMaxEntryBytes(n int64) Option {
	return func(x *Extractor) {
		x.maxEntryBytes = n
	}
}

func WithMaxTotalBytes(n int64) Option {
	return func(x *Extractor) {
		x.maxTotalBytes = n
	}
}

func (x *Extractor) Open(r io.ReaderAt, size int64) ([]ArchiveEntry, error) {
	return nil, errNotImplemented
}

func (x *Extractor) Normalize(e ArchiveEntry) (ArchiveEntry, error) {
	return ArchiveEntry{}, errNotImplemented
}

func (x *Extractor) Contain(e ArchiveEntry, root string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

func (x *Extractor) LinkTarget(e ArchiveEntry, root string) (string, error) {
	return "", errNotImplemented
}

func (x *Extractor) Extract(e ArchiveEntry, root string) (Stats, error) {
	return Stats{}, errNotImplemented
}

func (x *Extractor) Snapshot() (ExtractState, error) {
	return ExtractState{}, errNotImplemented
}

func (x *Extractor) Restore(s ExtractState) error {
	return errNotImplemented
}

func (x *Extractor) Register(e ArchiveEntry) error {
	return errNotImplemented
}

func (x *Extractor) Sequence() ([]int, error) {
	return nil, errNotImplemented
}

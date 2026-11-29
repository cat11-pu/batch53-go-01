package task

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	ErrInvalidDir     = errors.New("invalid directory")
	ErrInvalidCount   = errors.New("invalid count")
	ErrDirFull        = errors.New("directory name limit reached")
	ErrRetryExhausted = errors.New("retry budget exhausted")
	ErrEntryMismatch  = errors.New("entry identity mismatch")
	ErrEntryUnknown   = errors.New("entry not tracked")
	ErrEntryGone      = errors.New("entry missing")
	ErrEntryClosed    = errors.New("entry already closed")
	ErrOwnerInvalid   = errors.New("owner invalid")

	errAttemptMismatch = errors.New("temporary entry failed read-back verification")
)

const (
	atSymlinkNoFollow = 0x100
	atRemoveDir       = 0x200
)

// TempEntry is one temporary file or directory owned by the creator.
type TempEntry struct {
	Path   string
	Dir    bool
	Dev    uint64
	Ino    uint64
	UID    uint32
	Mode   fs.FileMode
	Ctime  time.Time
	Owner  string
	Closed bool
}

// Stats counts the work done by the creator.
type Stats struct {
	Created  int
	Retries  int
	Rejected int
	Swept    int
}

// Config tunes the creator.
type Config struct {
	MaxNames    int
	RetryBudget int
	TTL         time.Duration
}

type entryRecord struct {
	entry     TempEntry
	dirPath   string
	name      string
	dirDev    uint64
	dirIno    uint64
	createdAt time.Time
}

// Creator owns the ledger of temporary entries.
type Creator struct {
	cfg Config
	mu  sync.Mutex

	entries map[string]*entryRecord
	closed  map[string]TempEntry
	stats   Stats
}

// NewCreator builds a creator with the given limits.
func NewCreator(cfg Config) *Creator {
	return &Creator{
		cfg:     cfg,
		entries: make(map[string]*entryRecord),
		closed:  make(map[string]TempEntry),
	}
}

// Create makes n exclusive temporary files under dir.
func (c *Creator) Create(dir string, n int) ([]TempEntry, error) {
	return c.create(dir, n, false)
}

// CreateDir makes n exclusive temporary directories under dir.
func (c *Creator) CreateDir(dir string, n int) ([]TempEntry, error) {
	return c.create(dir, n, true)
}

func (c *Creator) create(dir string, n int, isDir bool) ([]TempEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if dir == "" {
		c.stats.Rejected++
		return nil, ErrInvalidDir
	}
	if n <= 0 {
		c.stats.Rejected++
		return nil, ErrInvalidCount
	}

	cleanDir := filepath.Clean(dir)
	if c.cfg.MaxNames <= 0 || n > c.cfg.MaxNames-c.namesLocked(cleanDir) {
		c.stats.Rejected++
		return nil, ErrDirFull
	}

	dirfd, dirStat, err := openDirNoFollow(cleanDir)
	if err != nil {
		c.stats.Rejected++
		return nil, ErrInvalidDir
	}
	defer syscall.Close(dirfd)

	if err := verifyDirPath(cleanDir, dirStat.Dev, dirStat.Ino); err != nil {
		c.stats.Rejected++
		return nil, ErrInvalidDir
	}

	capacity := n
	if capacity > 1024 {
		capacity = 1024
	}
	made := make([]TempEntry, 0, capacity)
	for i := 0; i < n; i++ {
		entry, createErr := c.createOneWithRetry(cleanDir, dirfd, dirStat, isDir)
		if createErr != nil {
			for j := len(made) - 1; j >= 0; j-- {
				removeIfSame(dirfd, made[j].Path, made[j].Dev, made[j].Ino, made[j].Dir)
			}
			c.stats.Rejected++
			return nil, createErr
		}
		made = append(made, entry)
	}

	if err := verifyDirPath(cleanDir, dirStat.Dev, dirStat.Ino); err != nil {
		for j := len(made) - 1; j >= 0; j-- {
			removeIfSame(dirfd, made[j].Path, made[j].Dev, made[j].Ino, made[j].Dir)
		}
		c.stats.Rejected++
		return nil, ErrRetryExhausted
	}

	for _, entry := range made {
		key := filepath.Clean(entry.Path)
		c.entries[key] = &entryRecord{
			entry:     entry,
			dirPath:   cleanDir,
			name:      filepath.Base(entry.Path),
			dirDev:    uint64(dirStat.Dev),
			dirIno:    uint64(dirStat.Ino),
			createdAt: entry.Ctime,
		}
	}
	c.stats.Created += len(made)

	out := make([]TempEntry, len(made))
	copy(out, made)
	return out, nil
}

func (c *Creator) createOneWithRetry(dir string, dirfd int, dirStat syscall.Stat_t, isDir bool) (TempEntry, error) {
	retries := c.cfg.RetryBudget
	if retries < 0 {
		retries = 0
	}
	for attempt := 0; ; attempt++ {
		entry, err := c.createOne(dir, dirfd, dirStat, isDir)
		if err == nil {
			return entry, nil
		}
		if !errors.Is(err, errAttemptMismatch) {
			return TempEntry{}, err
		}
		if attempt >= retries {
			return TempEntry{}, ErrRetryExhausted
		}
		c.stats.Retries++
	}
}

func (c *Creator) createOne(dir string, dirfd int, dirStat syscall.Stat_t, isDir bool) (TempEntry, error) {
	for nameAttempt := 0; nameAttempt < 64; nameAttempt++ {
		name, err := randomName()
		if err != nil {
			return TempEntry{}, err
		}

		entry, _, err := createNamedEntry(dirfd, name, isDir)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return TempEntry{}, err
		}

		entry.Path = filepath.Join(dir, name)
		if err := verifyDirPath(dir, dirStat.Dev, dirStat.Ino); err != nil {
			removeIfSame(dirfd, entry.Path, entry.Dev, entry.Ino, entry.Dir)
			return TempEntry{}, errAttemptMismatch
		}

		var pathStat syscall.Stat_t
		if err := fstatat(dirfd, name, &pathStat, atSymlinkNoFollow); err != nil {
			removeIfSame(dirfd, entry.Path, entry.Dev, entry.Ino, entry.Dir)
			return TempEntry{}, errAttemptMismatch
		}
		if !sameIdentity(entry, pathStat) ||
			statMode(&pathStat) != entry.Mode ||
			statCtime(pathStat) != entry.Ctime {
			removeIfSame(dirfd, entry.Path, entry.Dev, entry.Ino, entry.Dir)
			return TempEntry{}, errAttemptMismatch
		}
		if err := verifyDirPath(dir, dirStat.Dev, dirStat.Ino); err != nil {
			removeIfSame(dirfd, entry.Path, entry.Dev, entry.Ino, entry.Dir)
			return TempEntry{}, errAttemptMismatch
		}
		if !completeIdentity(entry) {
			removeIfSame(dirfd, entry.Path, entry.Dev, entry.Ino, entry.Dir)
			return TempEntry{}, errAttemptMismatch
		}
		return entry, nil
	}
	return TempEntry{}, ErrRetryExhausted
}

func createNamedEntry(dirfd int, name string, isDir bool) (TempEntry, bool, error) {
	if isDir {
		if err := syscall.Mkdirat(dirfd, name, 0o700); err != nil {
			return TempEntry{}, false, err
		}
		fd, err := syscall.Openat(dirfd, name,
			syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return TempEntry{}, false, err
		}
		return finishCreatedEntry(dirfd, name, fd, true)
	}

	fd, err := syscall.Openat(dirfd, name,
		syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return TempEntry{}, false, err
	}
	return finishCreatedEntry(dirfd, name, fd, false)
}

func finishCreatedEntry(dirfd int, name string, fd int, isDir bool) (TempEntry, bool, error) {
	defer syscall.Close(fd)

	mode := uint32(0o600)
	if isDir {
		mode = 0o700
	}
	if err := syscall.Fchmod(fd, mode); err != nil {
		return TempEntry{}, false, err
	}

	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return TempEntry{}, false, err
	}

	entry := TempEntry{
		Dir:   isDir,
		Dev:   uint64(st.Dev),
		Ino:   uint64(st.Ino),
		UID:   st.Uid,
		Mode:  statMode(&st),
		Ctime: statCtime(st),
	}
	if !identityFilled(entry) || st.Uid != uint32(os.Geteuid()) ||
		st.Mode&syscall.S_IFMT != wantedType(isDir) ||
		st.Mode&0o777 != mode {
		removeIfSame(dirfd, name, entry.Dev, entry.Ino, isDir)
		return entry, true, errAttemptMismatch
	}

	var pathStat syscall.Stat_t
	if err := fstatat(dirfd, name, &pathStat, atSymlinkNoFollow); err != nil {
		removeIfSame(dirfd, name, entry.Dev, entry.Ino, isDir)
		return entry, true, errAttemptMismatch
	}
	if !sameIdentity(entry, pathStat) ||
		statMode(&pathStat) != entry.Mode ||
		statCtime(pathStat) != entry.Ctime {
		removeIfSame(dirfd, name, entry.Dev, entry.Ino, isDir)
		return entry, true, errAttemptMismatch
	}
	return entry, true, nil
}

func wantedType(isDir bool) uint32 {
	if isDir {
		return syscall.S_IFDIR
	}
	return syscall.S_IFREG
}

// Reverify re-reads one entry and checks its identity.
func (c *Creator) Reverify(e TempEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := filepath.Clean(e.Path)
	rec, ok := c.entries[key]
	if !ok {
		if _, closed := c.closed[key]; closed {
			return ErrEntryClosed
		}
		return ErrEntryUnknown
	}
	return c.reverifyRecordLocked(rec)
}

func (c *Creator) reverifyRecordLocked(rec *entryRecord) error {
	dirfd, err := openRecordDir(rec)
	if err != nil {
		return err
	}
	defer syscall.Close(dirfd)

	var st syscall.Stat_t
	if err := fstatat(dirfd, rec.name, &st, atSymlinkNoFollow); err != nil {
		return statError(err)
	}
	if st.Mode&syscall.S_IFMT != wantedType(rec.entry.Dir) ||
		!sameIdentity(rec.entry, st) ||
		statMode(&st) != rec.entry.Mode {
		return ErrEntryMismatch
	}
	return nil
}

// Close removes one entry from disk and from the ledger.
func (c *Creator) Close(e TempEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := filepath.Clean(e.Path)
	rec, ok := c.entries[key]
	if !ok {
		if _, closed := c.closed[key]; closed {
			return ErrEntryClosed
		}
		return ErrEntryUnknown
	}
	_, err := c.closeRecordLocked(rec)
	return err
}

func (c *Creator) closeRecordLocked(rec *entryRecord) (bool, error) {
	dirfd, err := openRecordDir(rec)
	if err != nil {
		c.retireClosedLocked(rec)
		return true, err
	}
	defer syscall.Close(dirfd)

	if err := removeRecordAt(dirfd, rec, false); err != nil {
		if errors.Is(err, ErrEntryGone) || errors.Is(err, ErrEntryMismatch) {
			c.retireClosedLocked(rec)
			return true, err
		}
		return false, err
	}
	c.retireClosedLocked(rec)
	return true, nil
}

// CloseAll closes every tracked entry under dir.
func (c *Creator) CloseAll(dir string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cleanDir := filepath.Clean(dir)
	paths := make([]string, 0)
	for path, rec := range c.entries {
		if rec.dirPath == cleanDir {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)

	closedCount := 0
	var firstErr error
	for _, path := range paths {
		rec, ok := c.entries[path]
		if !ok {
			continue
		}
		removed, err := c.closeRecordLocked(rec)
		if removed {
			closedCount++
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return closedCount, firstErr
}

// Sweep reclaims tracked entries older than the TTL.
func (c *Creator) Sweep(now time.Time) []TempEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	paths := make([]string, 0, len(c.entries))
	for path := range c.entries {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	swept := make([]TempEntry, 0)
	for _, path := range paths {
		rec, ok := c.entries[path]
		if !ok || rec.entry.Closed {
			continue
		}
		if !now.After(rec.createdAt.Add(c.cfg.TTL)) {
			continue
		}

		dirfd, err := openRecordDir(rec)
		if err != nil {
			delete(c.entries, path)
			continue
		}

		var st syscall.Stat_t
		statErr := fstatat(dirfd, rec.name, &st, atSymlinkNoFollow)
		if statErr != nil || !sweepEligible(rec, st) {
			syscall.Close(dirfd)
			delete(c.entries, path)
			continue
		}

		err = removeRecordAt(dirfd, rec, true)
		syscall.Close(dirfd)
		if err != nil {
			if errors.Is(err, ErrEntryGone) || errors.Is(err, ErrEntryMismatch) {
				delete(c.entries, path)
			}
			continue
		}

		delete(c.entries, path)
		c.stats.Swept++
		out := rec.entry
		out.Closed = true
		swept = append(swept, out)
	}
	return swept
}

// Adopt records an owner for one tracked entry.
func (c *Creator) Adopt(e TempEntry, owner string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if owner == "" {
		return ErrOwnerInvalid
	}
	key := filepath.Clean(e.Path)
	rec, ok := c.entries[key]
	if !ok {
		if _, closed := c.closed[key]; closed {
			return ErrEntryClosed
		}
		return ErrEntryUnknown
	}
	rec.entry.Owner = owner
	return nil
}

// Names reports how many tracked entries live in dir.
func (c *Creator) Names(dir string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.namesLocked(filepath.Clean(dir))
}

func (c *Creator) namesLocked(dir string) int {
	count := 0
	for _, rec := range c.entries {
		if rec.dirPath == dir {
			count++
		}
	}
	return count
}

// Lookup returns a copy of the tracked entry at path.
func (c *Creator) Lookup(path string) (TempEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rec, ok := c.entries[filepath.Clean(path)]
	if !ok {
		return TempEntry{}, false
	}
	return rec.entry, true
}

// Stats returns a copy of the running counters.
func (c *Creator) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *Creator) retireClosedLocked(rec *entryRecord) {
	key := filepath.Clean(rec.entry.Path)
	delete(c.entries, key)
	closed := rec.entry
	closed.Closed = true
	c.closed[key] = closed
}

func randomName() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func openDirNoFollow(path string) (int, syscall.Stat_t, error) {
	fd, err := syscall.Open(path,
		syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, syscall.Stat_t{}, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return -1, syscall.Stat_t{}, err
	}
	return fd, st, nil
}

func openRecordDir(rec *entryRecord) (int, error) {
	dirfd, st, err := openDirNoFollow(rec.dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			return -1, ErrEntryGone
		}
		return -1, ErrEntryMismatch
	}
	if uint64(st.Dev) != rec.dirDev || uint64(st.Ino) != rec.dirIno {
		syscall.Close(dirfd)
		return -1, ErrEntryMismatch
	}
	return dirfd, nil
}

func verifyDirPath(path string, wantDev uint64, wantIno uint64) error {
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		return err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR ||
		uint64(st.Dev) != wantDev || uint64(st.Ino) != wantIno {
		return ErrEntryMismatch
	}
	return nil
}

func removeRecordAt(dirfd int, rec *entryRecord, checkCtime bool) error {
	var st syscall.Stat_t
	if err := fstatat(dirfd, rec.name, &st, atSymlinkNoFollow); err != nil {
		return statError(err)
	}
	if st.Mode&syscall.S_IFMT != wantedType(rec.entry.Dir) ||
		!sameObject(rec.entry, st) {
		return ErrEntryMismatch
	}
	if checkCtime && statCtime(st) != rec.entry.Ctime {
		return ErrEntryMismatch
	}
	if rec.entry.Dir {
		return removeTreeAt(dirfd, rec.name, rec.entry.Dev, rec.entry.Ino)
	}
	return unlinkat(dirfd, rec.name, 0)
}

func removeIfSame(dirfd int, path string, dev uint64, ino uint64, isDir bool) {
	name := filepath.Base(path)
	var st syscall.Stat_t
	if err := fstatat(dirfd, name, &st, atSymlinkNoFollow); err != nil {
		return
	}
	if uint64(st.Dev) != dev || uint64(st.Ino) != ino ||
		st.Mode&syscall.S_IFMT != wantedType(isDir) {
		return
	}
	if isDir {
		_ = removeTreeAt(dirfd, name, dev, ino)
		return
	}
	_ = unlinkat(dirfd, name, 0)
}

func removeTreeAt(parent int, name string, wantDev uint64, wantIno uint64) error {
	fd, err := syscall.Openat(parent, name,
		syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return statError(err)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return err
	}
	if uint64(st.Dev) != wantDev || uint64(st.Ino) != wantIno {
		syscall.Close(fd)
		return ErrEntryMismatch
	}

	file := os.NewFile(uintptr(fd), name)
	names, err := file.Readdirnames(-1)
	if err != nil {
		file.Close()
		return err
	}
	for _, child := range names {
		var childStat syscall.Stat_t
		if err := fstatat(fd, child, &childStat, atSymlinkNoFollow); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			file.Close()
			return err
		}
		if childStat.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			if err := removeTreeAt(fd, child, uint64(childStat.Dev), uint64(childStat.Ino)); err != nil {
				file.Close()
				return err
			}
			continue
		}
		if err := unlinkat(fd, child, 0); err != nil && !os.IsNotExist(err) {
			file.Close()
			return err
		}
	}
	file.Close()
	return unlinkat(parent, name, atRemoveDir)
}

func sameIdentity(entry TempEntry, st syscall.Stat_t) bool {
	return sameObject(entry, st) && entry.UID == st.Uid
}

func sameObject(entry TempEntry, st syscall.Stat_t) bool {
	return entry.Dev == uint64(st.Dev) && entry.Ino == uint64(st.Ino)
}

func sweepEligible(rec *entryRecord, st syscall.Stat_t) bool {
	return st.Mode&syscall.S_IFMT == wantedType(rec.entry.Dir) &&
		rec.entry.Dev == uint64(st.Dev) &&
		rec.entry.Ino == uint64(st.Ino) &&
		rec.entry.Ctime.Equal(statCtime(st))
}

func identityFilled(entry TempEntry) bool {
	return entry.Dev != 0 && entry.Ino != 0 && entry.Mode != 0 && !entry.Ctime.IsZero()
}

func completeIdentity(entry TempEntry) bool {
	return entry.Path != "" && identityFilled(entry)
}

func statCtime(st syscall.Stat_t) time.Time {
	return time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
}

func statError(err error) error {
	if os.IsNotExist(err) {
		return ErrEntryGone
	}
	return err
}

func statMode(st *syscall.Stat_t) fs.FileMode {
	mode := fs.FileMode(st.Mode & 0o777)
	if st.Mode&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if st.Mode&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if st.Mode&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		mode |= fs.ModeDir
	case syscall.S_IFLNK:
		mode |= fs.ModeSymlink
	case syscall.S_IFIFO:
		mode |= fs.ModeNamedPipe
	case syscall.S_IFSOCK:
		mode |= fs.ModeSocket
	case syscall.S_IFBLK:
		mode |= fs.ModeDevice
	case syscall.S_IFCHR:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	}
	return mode
}

func fstatat(dirfd int, name string, st *syscall.Stat_t, flags int) error {
	namePtr, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall6(
		syscall.SYS_NEWFSTATAT,
		uintptr(dirfd),
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(st)),
		uintptr(flags),
		0,
		0,
	)
	if errno != 0 {
		return errno
	}
	return nil
}

func unlinkat(dirfd int, name string, flags int) error {
	namePtr, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall(
		syscall.SYS_UNLINKAT,
		uintptr(dirfd),
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(flags),
	)
	if errno != 0 {
		return errno
	}
	return nil
}

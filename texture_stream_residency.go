package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidTexture  = errors.New("invalid texture")
	ErrInvalidPage     = errors.New("invalid page")
	ErrInvalidPriority = errors.New("invalid priority")
	ErrUnknownTicket   = errors.New("unknown ticket")
	ErrStaleTicket     = errors.New("stale ticket")
	ErrTicketState     = errors.New("ticket state conflict")
	ErrResidentFull    = errors.New("resident full")
	ErrNoResidentPage  = errors.New("no resident page")
	ErrBadSnapshot     = errors.New("bad snapshot")
)

// PageState 是纹理页票据的状态。
type PageState int

const (
	PagePending PageState = iota + 1
	PageResident
	PageCancelled
)

// PageTicket 是一次页请求的票据。
type PageTicket struct {
	TexID uint32
	Mip   int
	Page  int
	Gen   uint64
}

// PageRef 指向一张驻留页。
type PageRef struct {
	TexID    uint32
	Mip      int
	Page     int
	Priority int
	Gen      uint64
}

// PageData 是回包里的页数据。
type PageData struct {
	Bytes []byte
}

// StreamCaps 是流式加载的硬上限。
type StreamCaps struct {
	MaxResident         int
	MaxPerTexture       int
	MaxEvictPerComplete int
}

// StreamStats 是流式加载计数。
type StreamStats struct {
	Pending       int
	Resident      int
	Deferred      int
	DeferredSlots int
	Completed     int
	Dropped       int
	Evicted       int
}

// StreamSnapshot 是可导出的流式状态。
type StreamSnapshot struct {
	NextGen  uint64
	Tickets  []PageTicket
	Resident []PageRef
}

type pageKey struct {
	texID uint32
	mip   int
	page  int
}

type ticketRecord struct {
	state    PageState
	priority int
}

type residentPage struct {
	ref     PageRef
	order   uint64
	samples int
	data    []byte
}

type deferredPage struct {
	ref     PageRef
	order   uint64
	samples int
	data    []byte
}

// TextureStreamer 维护纹理页从请求到驻留的状态机。
type TextureStreamer struct {
	mu   sync.Mutex
	caps StreamCaps

	nextGen uint64
	seq     uint64

	tickets  map[PageTicket]*ticketRecord
	pending  map[pageKey]PageTicket
	resident map[pageKey]*residentPage
	deferred map[PageTicket]*deferredPage

	completed int
	dropped   int
	evicted   int
}

// NewStreamer 建立流式加载器。
func NewStreamer(caps StreamCaps) *TextureStreamer {
	return &TextureStreamer{
		caps:     caps,
		nextGen:  1,
		tickets:  make(map[PageTicket]*ticketRecord),
		pending:  make(map[pageKey]PageTicket),
		resident: make(map[pageKey]*residentPage),
		deferred: make(map[PageTicket]*deferredPage),
	}
}

func keyForTicket(ticket PageTicket) pageKey {
	return pageKey{texID: ticket.TexID, mip: ticket.Mip, page: ticket.Page}
}

func keyForRef(ref PageRef) pageKey {
	return pageKey{texID: ref.TexID, mip: ref.Mip, page: ref.Page}
}

func ticketForRef(ref PageRef) PageTicket {
	return PageTicket{TexID: ref.TexID, Mip: ref.Mip, Page: ref.Page, Gen: ref.Gen}
}

// Request 为一张页申请票据。
func (s *TextureStreamer) Request(texID uint32, mip, page int, priority int) (PageTicket, error) {
	if texID == 0 {
		return PageTicket{}, ErrInvalidTexture
	}
	if mip < 0 || page < 0 {
		return PageTicket{}, ErrInvalidPage
	}
	if priority < 0 || priority > 9 {
		return PageTicket{}, ErrInvalidPriority
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := pageKey{texID: texID, mip: mip, page: page}
	if ticket, ok := s.pending[key]; ok {
		rec := s.tickets[ticket]
		if priority > rec.priority {
			rec.priority = priority
		}
		return ticket, nil
	}

	ticket := PageTicket{TexID: texID, Mip: mip, Page: page, Gen: s.nextGen}
	s.nextGen++
	s.tickets[ticket] = &ticketRecord{state: PagePending, priority: priority}
	s.pending[key] = ticket
	return ticket, nil
}

// Cancel 取消一张等待中的票据。
func (s *TextureStreamer) Cancel(ticket PageTicket) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.tickets[ticket]
	if !ok {
		return ErrUnknownTicket
	}
	switch rec.state {
	case PagePending:
		rec.state = PageCancelled
		key := keyForTicket(ticket)
		if current, ok := s.pending[key]; ok && current == ticket {
			delete(s.pending, key)
		}
		return nil
	case PageCancelled:
		return nil
	default:
		return ErrTicketState
	}
}

// Complete 把回包数据落成一页驻留数据。
func (s *TextureStreamer) Complete(ticket PageTicket, data PageData) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.tickets[ticket]
	if !ok {
		return ErrUnknownTicket
	}
	switch rec.state {
	case PageCancelled:
		s.dropped++
		return ErrStaleTicket
	case PageResident:
		return ErrTicketState
	}

	key := keyForTicket(ticket)
	if current, ok := s.pending[key]; !ok || current != ticket {
		return ErrTicketState
	}

	existing := s.resident[key]
	adds := 1
	replacingClean := existing != nil && existing.samples == 0
	if replacingClean {
		adds = 0
	}

	totalSlots := len(s.resident) + len(s.deferred)
	texSlots := s.textureSlotsLocked(ticket.TexID)
	totalNeed := totalSlots + adds - s.caps.MaxResident
	texNeed := texSlots + adds - s.caps.MaxPerTexture
	if totalNeed < 0 {
		totalNeed = 0
	}
	if texNeed < 0 {
		texNeed = 0
	}

	required := totalNeed
	if texNeed > required {
		required = texNeed
	}
	if required > s.caps.MaxEvictPerComplete {
		return ErrResidentFull
	}

	selected, ok := s.selectEvictionsLocked(ticket.TexID, texNeed, required)
	if !ok {
		return ErrResidentFull
	}
	if len(selected) > s.caps.MaxEvictPerComplete {
		return ErrResidentFull
	}

	for _, page := range selected {
		s.evictResidentLocked(page)
	}
	if existing != nil && existing.samples > 0 {
		s.evictResidentLocked(existing)
	}

	var order uint64
	if replacingClean {
		order = existing.order
	} else {
		s.seq++
		order = s.seq
	}
	s.resident[key] = &residentPage{
		ref: PageRef{
			TexID:    ticket.TexID,
			Mip:      ticket.Mip,
			Page:     ticket.Page,
			Priority: rec.priority,
			Gen:      ticket.Gen,
		},
		order: order,
		data:  append([]byte(nil), data.Bytes...),
	}

	rec.state = PageResident
	delete(s.pending, key)
	s.completed++
	return nil
}

func (s *TextureStreamer) textureSlotsLocked(texID uint32) int {
	count := 0
	for key := range s.resident {
		if key.texID == texID {
			count++
		}
	}
	for ticket := range s.deferred {
		if ticket.TexID == texID {
			count++
		}
	}
	return count
}

func (s *TextureStreamer) selectEvictionsLocked(texID uint32, texNeed, required int) ([]*residentPage, bool) {
	selected := make([]*residentPage, 0, required)
	selectedKeys := make(map[pageKey]struct{}, required)

	if texNeed > 0 {
		candidates := s.sortedResidentsLocked(func(key pageKey) bool {
			return key.texID == texID && s.resident[key].samples == 0
		})
		if len(candidates) < texNeed {
			return nil, false
		}
		for _, page := range candidates[:texNeed] {
			selected = append(selected, page)
			selectedKeys[keyForRef(page.ref)] = struct{}{}
		}
	}

	remaining := required - len(selected)
	if remaining > 0 {
		candidates := s.sortedResidentsLocked(func(key pageKey) bool {
			_, used := selectedKeys[key]
			return !used && s.resident[key].samples == 0
		})
		if len(candidates) < remaining {
			return nil, false
		}
		selected = append(selected, candidates[:remaining]...)
	}
	return selected, true
}

func (s *TextureStreamer) sortedResidentsLocked(include func(pageKey) bool) []*residentPage {
	pages := make([]*residentPage, 0, len(s.resident))
	for key, page := range s.resident {
		if include(key) {
			pages = append(pages, page)
		}
	}
	sort.Slice(pages, func(i, j int) bool {
		if pages[i].ref.Priority != pages[j].ref.Priority {
			return pages[i].ref.Priority < pages[j].ref.Priority
		}
		if pages[i].order != pages[j].order {
			return pages[i].order < pages[j].order
		}
		if pages[i].ref.TexID != pages[j].ref.TexID {
			return pages[i].ref.TexID < pages[j].ref.TexID
		}
		if pages[i].ref.Mip != pages[j].ref.Mip {
			return pages[i].ref.Mip < pages[j].ref.Mip
		}
		return pages[i].ref.Page < pages[j].ref.Page
	})
	return pages
}

func (s *TextureStreamer) evictResidentLocked(page *residentPage) {
	key := keyForRef(page.ref)
	if current, ok := s.resident[key]; !ok || current != page {
		return
	}
	delete(s.resident, key)
	s.evicted++
	if page.samples > 0 {
		ticket := ticketForRef(page.ref)
		s.deferred[ticket] = &deferredPage{
			ref:     page.ref,
			order:   page.order,
			samples: page.samples,
			data:    page.data,
		}
	}
}

// Resident 返回某纹理已驻留的页。
func (s *TextureStreamer) Resident(texID uint32) []PageRef {
	s.mu.Lock()
	defer s.mu.Unlock()

	refs := make([]PageRef, 0)
	for key, page := range s.resident {
		if key.texID == texID {
			refs = append(refs, page.ref)
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Mip != refs[j].Mip {
			return refs[i].Mip < refs[j].Mip
		}
		return refs[i].Page < refs[j].Page
	})
	return refs
}

// Evict 驱逐某纹理的若干页。
func (s *TextureStreamer) Evict(texID uint32, pages int) ([]PageRef, error) {
	if pages <= 0 {
		return nil, ErrInvalidPage
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	candidates := s.sortedResidentsLocked(func(key pageKey) bool {
		return key.texID == texID
	})
	if len(candidates) == 0 {
		return nil, ErrNoResidentPage
	}
	if pages > len(candidates) {
		pages = len(candidates)
	}

	gone := make([]PageRef, 0, pages)
	for _, page := range candidates[:pages] {
		gone = append(gone, page.ref)
		s.evictResidentLocked(page)
	}
	return gone, nil
}

// BeginSample 标记一张驻留页正在被采样。
func (s *TextureStreamer) BeginSample(ref PageRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	page, ok := s.resident[keyForRef(ref)]
	if !ok || page.ref.Gen != ref.Gen {
		return ErrNoResidentPage
	}
	page.samples++
	return nil
}

// EndSample 结束一次采样。
func (s *TextureStreamer) EndSample(ref PageRef) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := keyForRef(ref)
	if page, ok := s.resident[key]; ok && page.ref.Gen == ref.Gen {
		if page.samples <= 0 {
			return ErrTicketState
		}
		page.samples--
		return nil
	}

	ticket := ticketForRef(ref)
	if page, ok := s.deferred[ticket]; ok {
		if page.samples <= 0 {
			return ErrTicketState
		}
		page.samples--
		if page.samples == 0 {
			delete(s.deferred, ticket)
		}
		return nil
	}
	return ErrNoResidentPage
}

// Pending 返回某纹理等待中的页数。
func (s *TextureStreamer) Pending(texID uint32) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for key := range s.pending {
		if key.texID == texID {
			count++
		}
	}
	return count
}

// Stats 返回流式加载计数。
func (s *TextureStreamer) Stats() StreamStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	return StreamStats{
		Pending:       len(s.pending),
		Resident:      len(s.resident),
		Deferred:      len(s.deferred),
		DeferredSlots: len(s.deferred),
		Completed:     s.completed,
		Dropped:       s.dropped,
		Evicted:       s.evicted,
	}
}

// Snapshot 导出流式状态。
func (s *TextureStreamer) Snapshot() StreamSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := StreamSnapshot{
		NextGen:  s.nextGen,
		Tickets:  make([]PageTicket, 0, len(s.pending)),
		Resident: make([]PageRef, 0, len(s.resident)),
	}
	for _, ticket := range s.pending {
		snap.Tickets = append(snap.Tickets, ticket)
	}
	sort.Slice(snap.Tickets, func(i, j int) bool {
		return snap.Tickets[i].Gen < snap.Tickets[j].Gen
	})
	for _, page := range s.resident {
		snap.Resident = append(snap.Resident, page.ref)
	}
	sort.Slice(snap.Resident, func(i, j int) bool {
		if snap.Resident[i].TexID != snap.Resident[j].TexID {
			return snap.Resident[i].TexID < snap.Resident[j].TexID
		}
		if snap.Resident[i].Mip != snap.Resident[j].Mip {
			return snap.Resident[i].Mip < snap.Resident[j].Mip
		}
		return snap.Resident[i].Page < snap.Resident[j].Page
	})
	return snap
}

// Restore 用快照整份替换流式状态。
func (s *TextureStreamer) Restore(snap StreamSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if snap.NextGen == 0 {
		return ErrBadSnapshot
	}

	maxGen := uint64(0)
	ticketSet := make(map[PageTicket]struct{}, len(snap.Tickets))
	pendingKeys := make(map[pageKey]struct{}, len(snap.Tickets))
	for _, ticket := range snap.Tickets {
		if ticket.TexID == 0 || ticket.Mip < 0 || ticket.Page < 0 || ticket.Gen == 0 {
			return ErrBadSnapshot
		}
		if _, exists := ticketSet[ticket]; exists {
			return ErrBadSnapshot
		}
		key := keyForTicket(ticket)
		if _, exists := pendingKeys[key]; exists {
			return ErrBadSnapshot
		}
		ticketSet[ticket] = struct{}{}
		pendingKeys[key] = struct{}{}
		if ticket.Gen > maxGen {
			maxGen = ticket.Gen
		}
	}

	residentKeys := make(map[pageKey]struct{}, len(snap.Resident))
	perTexture := make(map[uint32]int)
	for _, ref := range snap.Resident {
		if ref.TexID == 0 || ref.Mip < 0 || ref.Page < 0 || ref.Gen == 0 {
			return ErrBadSnapshot
		}
		if ref.Priority < 0 || ref.Priority > 9 {
			return ErrBadSnapshot
		}
		key := keyForRef(ref)
		if _, exists := residentKeys[key]; exists {
			return ErrBadSnapshot
		}
		ticket := ticketForRef(ref)
		if _, exists := ticketSet[ticket]; exists {
			return ErrBadSnapshot
		}
		residentKeys[key] = struct{}{}
		perTexture[ref.TexID]++
		ticketSet[ticket] = struct{}{}
		if ref.Gen > maxGen {
			maxGen = ref.Gen
		}
	}

	if len(snap.Resident) > s.caps.MaxResident {
		return ErrBadSnapshot
	}
	for _, count := range perTexture {
		if count > s.caps.MaxPerTexture {
			return ErrBadSnapshot
		}
	}

	tickets := make(map[PageTicket]*ticketRecord, len(snap.Tickets)+len(snap.Resident))
	pending := make(map[pageKey]PageTicket, len(snap.Tickets))
	for _, ticket := range snap.Tickets {
		tickets[ticket] = &ticketRecord{state: PagePending}
		pending[keyForTicket(ticket)] = ticket
	}

	resident := make(map[pageKey]*residentPage, len(snap.Resident))
	for i, ref := range snap.Resident {
		ticket := ticketForRef(ref)
		tickets[ticket] = &ticketRecord{state: PageResident, priority: ref.Priority}
		resident[keyForRef(ref)] = &residentPage{
			ref:   ref,
			order: uint64(i + 1),
		}
	}

	s.nextGen = snap.NextGen
	if s.nextGen <= maxGen {
		s.nextGen = maxGen + 1
	}
	s.seq = uint64(len(snap.Resident))
	s.tickets = tickets
	s.pending = pending
	s.resident = resident
	s.deferred = make(map[PageTicket]*deferredPage)
	s.completed = 0
	s.dropped = 0
	s.evicted = 0
	return nil
}

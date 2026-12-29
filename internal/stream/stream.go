package stream

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const (
	streamRingCap        = 4096
	streamPartialCap     = 64 << 10
	streamPartialHardCap = 4 * streamPartialCap
	streamPartialFlush   = 250 * time.Millisecond
	streamIndexStep      = 64
	streamMaxSpoolBytes  = 128 << 20
	streamMaxWatches     = 16
	streamMaxDoneWatches = 16
	streamAfterWait      = 250 * time.Millisecond
	streamMaxQueryOutput = 32 << 10
	streamMaxClippedLine = 4 << 10
	streamTailScanChunk  = 8192
	streamMaxEventRunes  = 500
	streamDefaultTail    = 50
	streamDefaultSearch  = 30
	MaxQueryLimit        = 500
	MaxContext           = 10
	streamDefaultCoolMs  = 1500
	MinCoolMs            = 200
	MaxCoolMs            = 60000
	MaxPendingEv         = 128
)

type Line struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"-"`
	Text string    `json:"text"`
}

type Event struct {
	WatchID         string `json:"watch_id"`
	Label           string `json:"label,omitempty"`
	Session         string `json:"session"`
	Kind            string `json:"kind"` // "match" or "exit"
	Pattern         string `json:"pattern,omitempty"`
	Seq             int64  `json:"seq,omitempty"`
	Line            string `json:"line,omitempty"`
	Before          []Line `json:"before,omitempty"`
	After           []Line `json:"after,omitempty"`
	Coalesced       int    `json:"coalesced,omitempty"`
	TotalLines      int64  `json:"total_lines"`
	ExitCode        *int   `json:"exit_code,omitempty"`
	SpoolPath       string `json:"spool_path,omitempty"`
	Wake            string `json:"wake"` // "turn" or "passive"
	RemainingActive int    `json:"remaining_active"`
	Timestamp       int64  `json:"timestamp"`
}

type WatchSummary struct {
	ID            string `json:"id"`
	Label         string `json:"label,omitempty"`
	Pattern       string `json:"pattern,omitempty"`
	Exclude       string `json:"exclude,omitempty"`
	OnExit        bool   `json:"on_exit,omitempty"`
	Mode          string `json:"mode"`
	Wake          string `json:"wake"`
	Active        bool   `json:"active"`
	Hits          int    `json:"hits"`
	ContextBefore int    `json:"context_before"`
	ContextAfter  int    `json:"context_after"`
	CooldownMs    int    `json:"cooldown_ms"`
}

type QueryReq struct {
	Mode     string
	Pattern  string
	Exclude  string
	FromLine int64
	ToLine   int64
	Limit    int
	Context  int
}

type WatchReq struct {
	Label         string
	Pattern       string
	Exclude       string
	OnExit        bool
	Mode          string
	Wake          string
	ContextBefore int
	ContextAfter  int
	CooldownMs    int
}

type indexEntry struct {
	seq    int64
	offset int64
}

type pendingMatch struct {
	event     Event
	targetSeq int64
	timer     *time.Timer
	done      bool
}

type streamWatch struct {
	id            string
	label         string
	pattern       string
	re            *regexp.Regexp
	exclude       string
	excludeRe     *regexp.Regexp
	onExit        bool
	mode          string // "once" or "continuous"
	wake          string // "turn" or "passive"
	contextBefore int
	contextAfter  int
	cooldownMs    int
	active        bool
	hits          int
	doneGen       int64

	cooling       bool
	cooldownTimer *time.Timer
	cooldownGen   int64
	coalesced     int
	latestSeq     int64
	latestLine    string
	latestBefore  []Line
}

type Log struct {
	sessionID   string
	keepSpool   bool
	exposeSpool bool
	onEvent     func(Event)

	mu             sync.Mutex
	partial        []byte
	flushTimer     *time.Timer
	flushGen       int64
	ring           []Line
	ringStart      int
	ringLen        int
	nextSeq        int64 // total committed lines (1-based last seq)
	bytes          int64
	spoolPath      string
	spool          *os.File
	spoolBuf       *bufio.Writer
	spoolOffset    int64
	spoolTruncated bool
	spoolIndex     []indexEntry

	watches  map[string]*streamWatch
	watchSeq int
	doneSeq  int64
	pending  []*pendingMatch

	exited   bool
	exitCode int
	closed   bool
}

func NewLog(sessionID, spoolPath string, keepSpool, exposeSpool bool, onEvent func(Event)) (*Log, error) {
	var f *os.File
	var err error
	actualPath := spoolPath
	if actualPath != "" {
		if dir := filepath.Dir(actualPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return nil, fmt.Errorf("create spool directory: %w", err)
			}
		}
		f, err = os.OpenFile(actualPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return nil, fmt.Errorf("open spool file: %w", err)
		}
	} else {
		f, err = os.CreateTemp("", "omp-tabs-stream-"+sanitizeTempPart(sessionID)+"-*.log")
		if err != nil {
			return nil, fmt.Errorf("create temp spool file: %w", err)
		}
		actualPath = f.Name()
		keepSpool = false
	}
	return &Log{
		sessionID:   sessionID,
		keepSpool:   keepSpool,
		exposeSpool: exposeSpool,
		onEvent:     onEvent,
		ring:        make([]Line, streamRingCap),
		spoolPath:   actualPath,
		spool:       f,
		spoolBuf:    bufio.NewWriterSize(f, 64<<10),
		spoolIndex:  []indexEntry{{seq: 1, offset: 0}},
		watches:     make(map[string]*streamWatch),
	}, nil
}

// SetSessionID changes the session identifier reported in events and status.
func (s *Log) SetSessionID(id string) {
	s.mu.Lock()
	s.sessionID = id
	s.mu.Unlock()
}

func sanitizeTempPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "term"
	}
	return b.String()
}

func (s *Log) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var emit []Event
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return len(p), nil
	}
	s.bytes += int64(len(p))
	for _, b := range p {
		if b == '\n' {
			raw := append([]byte(nil), s.partial...)
			s.partial = s.partial[:0]
			emit = append(emit, s.commitLocked(raw)...)
			continue
		}
		s.partial = append(s.partial, b)
		n := len(s.partial)
		if n < streamPartialCap || (n != streamPartialCap && n%1024 != 0) {
			continue
		}
		if cut := safeSplitPoint(s.partial); cut > 0 {
			emit = append(emit, s.commitLocked(s.takePartialPrefixLocked(cut))...)
		} else if n >= streamPartialHardCap {
			// One unterminated escape sequence or malformed rune fills the
			// buffer; force a UTF-8-safe split once it grows too large.
			cut := utf8PrefixLen(s.partial, streamPartialCap)
			if cut <= 0 {
				cut = min(len(s.partial), streamPartialCap)
			}
			emit = append(emit, s.commitLocked(s.takePartialPrefixLocked(cut))...)
		}
	}
	if len(s.partial) > 0 {
		s.scheduleFlushLocked()
	} else {
		s.stopFlushLocked()
	}
	s.mu.Unlock()
	s.emitAll(emit)
	return len(p), nil
}

func (s *Log) takePartialPrefixLocked(cut int) []byte {
	if cut > len(s.partial) {
		cut = len(s.partial)
	}
	if cut <= 0 {
		return nil
	}
	raw := append([]byte(nil), s.partial[:cut]...)
	rest := len(s.partial) - cut
	if rest > 0 {
		copy(s.partial, s.partial[cut:])
		s.partial = s.partial[:rest]
	} else if cap(s.partial) > 4*streamPartialCap {
		s.partial = nil
	} else {
		s.partial = s.partial[:0]
	}
	return raw
}

// utf8PrefixLen returns the largest prefix length <= maxBytes that does not
// split a UTF-8 rune.
func utf8PrefixLen(b []byte, maxBytes int) int {
	if maxBytes >= len(b) {
		return len(b)
	}
	if maxBytes <= 0 {
		return 0
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
}

// safeSplitPoint returns the largest prefix length of buf that ends on a
// UTF-8 rune boundary and outside any ANSI escape sequence, or 0 when the
// whole buffer is one unterminated sequence/rune.
func safeSplitPoint(buf []byte) int {
	const (
		stNormal = iota
		stEsc
		stCSI
		stString
		stStringEsc
	)
	state := stNormal
	lastSafe := 0
	for i := 0; i < len(buf); {
		b := buf[i]
		switch state {
		case stNormal:
			if b == 0x1b {
				state = stEsc
				i++
				continue
			}
			if b < 0x80 {
				i++
				lastSafe = i
				continue
			}
			if !utf8.FullRune(buf[i:]) {
				return lastSafe
			}
			r, size := utf8.DecodeRune(buf[i:])
			if r == utf8.RuneError && size == 1 {
				i++
			} else {
				i += size
			}
			lastSafe = i
		case stEsc:
			switch {
			case b >= 0x20 && b <= 0x2f:
				i++
			case b == '[':
				state = stCSI
				i++
			case b == ']', b == 'P', b == 'X', b == '^', b == '_':
				state = stString
				i++
			default:
				state = stNormal
				i++
				lastSafe = i
			}
		case stCSI:
			if b >= 0x40 && b <= 0x7e {
				state = stNormal
				i++
				lastSafe = i
			} else if b >= 0x20 && b <= 0x3f {
				i++
			} else {
				state = stNormal
			}
		case stString:
			if b == 0x07 {
				state = stNormal
				i++
				lastSafe = i
			} else if b == 0x1b {
				state = stStringEsc
				i++
			} else {
				i++
			}
		case stStringEsc:
			if b == '\\' {
				state = stNormal
				i++
				lastSafe = i
			} else {
				state = stString
			}
		}
	}
	if state == stNormal {
		return len(buf)
	}
	return lastSafe
}

func (s *Log) Flush() {
	var emit []Event
	s.mu.Lock()
	emit = s.flushLocked()
	s.flushSpoolLocked()
	s.mu.Unlock()
	s.emitAll(emit)
}

func (s *Log) flushSpoolLocked() {
	if s.spoolBuf == nil {
		return
	}
	if err := s.spoolBuf.Flush(); err != nil {
		s.spoolTruncated = true
	}
}

func (s *Log) flushLocked() []Event {
	s.stopFlushLocked()
	if s.closed || len(s.partial) == 0 {
		return nil
	}
	raw := append([]byte(nil), s.partial...)
	s.partial = s.partial[:0]
	return s.commitLocked(raw)
}

func (s *Log) scheduleFlushLocked() {
	if s.flushTimer != nil {
		s.flushTimer.Stop()
	}
	s.flushGen++
	gen := s.flushGen
	s.flushTimer = time.AfterFunc(streamPartialFlush, func() {
		var emit []Event
		s.mu.Lock()
		if !s.closed && s.flushGen == gen && len(s.partial) > 0 {
			emit = s.flushLocked()
			s.flushSpoolLocked()
		}
		s.mu.Unlock()
		s.emitAll(emit)
	})
}

func (s *Log) stopFlushLocked() {
	if s.flushTimer != nil {
		s.flushTimer.Stop()
		s.flushTimer = nil
	}
	s.flushGen++
}

func cleanStreamLine(raw []byte) string {
	// Remove trailing CRs first so CRLF never looks like an overwrite.
	text := strings.TrimRight(string(raw), "\r")
	text = ansi.Strip(text)
	// Handle standalone carriage-return updates (e.g. "10%\r100%" -> "100%").
	if strings.ContainsRune(text, '\r') {
		parts := strings.Split(text, "\r")
		chosen := ""
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i] != "" {
				chosen = parts[i]
				break
			}
		}
		text = chosen
	}
	// Strip non-tab control characters (C0, DEL and C1).
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r == '\t' || (r >= 0x20 && r != 0x7f && !(r >= 0x80 && r <= 0x9f)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Log) commitLocked(raw []byte) []Event {
	text := cleanStreamLine(raw)
	s.nextSeq++
	sl := Line{Seq: s.nextSeq, Time: time.Now(), Text: text}

	// Write into memory ring buffer.
	if s.ringLen < streamRingCap {
		idx := (s.ringStart + s.ringLen) % streamRingCap
		s.ring[idx] = sl
		s.ringLen++
	} else {
		s.ring[s.ringStart] = sl
		s.ringStart = (s.ringStart + 1) % streamRingCap
	}

	// Write into disk spool with 1:1 line numbering (buffered).
	if s.spool != nil && s.spoolBuf != nil && !s.spoolTruncated {
		lineBytes := text + "\n"
		if s.spoolOffset+int64(len(lineBytes)) > streamMaxSpoolBytes {
			s.spoolTruncated = true
		} else {
			if (sl.Seq-1)%streamIndexStep == 0 && sl.Seq > 1 {
				s.spoolIndex = append(s.spoolIndex, indexEntry{seq: sl.Seq, offset: s.spoolOffset})
			}
			if n, err := s.spoolBuf.WriteString(lineBytes); err == nil {
				s.spoolOffset += int64(n)
			} else {
				s.spoolTruncated = true
			}
		}
	}

	var emit []Event
	// Feed pending after-context captures first.
	emit = append(emit, s.feedPendingLocked(sl)...)
	// Evaluate active watches against the newly committed line.
	emit = append(emit, s.evalWatchesLocked(sl)...)
	return emit
}

func (s *Log) feedPendingLocked(sl Line) []Event {
	if len(s.pending) == 0 {
		return nil
	}
	var emit []Event
	kept := s.pending[:0]
	for _, pm := range s.pending {
		if pm.done {
			continue
		}
		if sl.Seq > pm.event.Seq {
			pm.event.After = append(pm.event.After, clipStreamLine(sl))
		}
		if sl.Seq >= pm.targetSeq {
			pm.done = true
			if pm.timer != nil {
				pm.timer.Stop()
			}
			pm.event.TotalLines = s.nextSeq
			pm.event.RemainingActive = s.activeCountLocked()
			emit = append(emit, pm.event)
			continue
		}
		kept = append(kept, pm)
	}
	s.pending = kept
	return emit
}

func (s *Log) ringBeforeLocked(seq int64, n int) []Line {
	if n <= 0 || s.ringLen == 0 {
		return nil
	}
	var out []Line
	start := seq - int64(n)
	if start < 1 {
		start = 1
	}
	for q := start; q < seq; q++ {
		if sl, ok := s.ringGetLocked(q); ok {
			out = append(out, clipStreamLine(sl))
		}
	}
	return out
}

func (s *Log) ringGetLocked(seq int64) (Line, bool) {
	if s.ringLen == 0 {
		return Line{}, false
	}
	first := s.nextSeq - int64(s.ringLen) + 1
	if seq < first || seq > s.nextSeq {
		return Line{}, false
	}
	pos := (s.ringStart + int(seq-first)) % streamRingCap
	return s.ring[pos], true
}

func (s *Log) evalWatchesLocked(sl Line) []Event {
	if len(s.watches) == 0 {
		return nil
	}
	var emit []Event
	for _, w := range s.watches {
		if !w.active || w.re == nil {
			continue
		}
		if w.excludeRe != nil && w.excludeRe.MatchString(sl.Text) {
			continue
		}
		if !w.re.MatchString(sl.Text) {
			continue
		}
		w.hits++
		before := s.ringBeforeLocked(sl.Seq, w.contextBefore)
		if w.mode == "once" {
			w.active = false
			w.doneGen = s.doneSeq
			s.doneSeq++
			s.pruneDoneWatchesLocked()
			ev := s.makeMatchEventLocked(w, sl, before, 0)
			emit = append(emit, s.scheduleAfterLocked(ev, w.contextAfter)...)
			continue
		}
		// continuous mode
		if w.cooling {
			w.coalesced++
			w.latestSeq = sl.Seq
			w.latestLine = clipRunes(sl.Text, streamMaxEventRunes)
			w.latestBefore = before
			continue
		}
		ev := s.makeMatchEventLocked(w, sl, before, 0)
		emit = append(emit, s.scheduleAfterLocked(ev, w.contextAfter)...)
		w.cooling = true
		s.startCooldownLocked(w)
	}
	return emit
}

func (s *Log) startCooldownLocked(w *streamWatch) {
	if w.cooldownTimer != nil {
		w.cooldownTimer.Stop()
	}
	w.cooldownGen++
	gen := w.cooldownGen
	dur := time.Duration(w.cooldownMs) * time.Millisecond
	w.cooldownTimer = time.AfterFunc(dur, func() {
		var emit []Event
		s.mu.Lock()
		if !s.closed && w.cooldownGen == gen {
			if w.coalesced > 0 && w.active {
				ev := Event{
					WatchID:         w.id,
					Label:           w.label,
					Session:         s.sessionID,
					Kind:            "match",
					Pattern:         w.pattern,
					Seq:             w.latestSeq,
					Line:            w.latestLine,
					Before:          w.latestBefore,
					Coalesced:       w.coalesced,
					TotalLines:      s.nextSeq,
					SpoolPath:       s.exposedSpoolLocked(),
					Wake:            w.wake,
					RemainingActive: s.activeCountLocked(),
					Timestamp:       time.Now().UnixMilli(),
				}
				w.coalesced = 0
				w.latestBefore = nil
				emit = append(emit, ev)
				s.startCooldownLocked(w)
			} else {
				w.cooling = false
				w.cooldownTimer = nil
			}
		}
		s.mu.Unlock()
		s.emitAll(emit)
	})
}

func (s *Log) makeMatchEventLocked(w *streamWatch, sl Line, before []Line, coalesced int) Event {
	return Event{
		WatchID:         w.id,
		Label:           w.label,
		Session:         s.sessionID,
		Kind:            "match",
		Pattern:         w.pattern,
		Seq:             sl.Seq,
		Line:            clipRunes(sl.Text, streamMaxEventRunes),
		Before:          before,
		Coalesced:       coalesced,
		TotalLines:      s.nextSeq,
		SpoolPath:       s.exposedSpoolLocked(),
		Wake:            w.wake,
		RemainingActive: s.activeCountLocked(),
		Timestamp:       time.Now().UnixMilli(),
	}
}

func (s *Log) scheduleAfterLocked(ev Event, after int) []Event {
	if after <= 0 {
		return []Event{ev}
	}
	pm := &pendingMatch{
		event:     ev,
		targetSeq: ev.Seq + int64(after),
	}
	pm.timer = time.AfterFunc(streamAfterWait, func() {
		var emit []Event
		s.mu.Lock()
		if !s.closed && !pm.done {
			pm.done = true
			pm.event.TotalLines = s.nextSeq
			pm.event.RemainingActive = s.activeCountLocked()
			emit = append(emit, pm.event)
			s.prunePendingLocked()
		}
		s.mu.Unlock()
		s.emitAll(emit)
	})
	s.pending = append(s.pending, pm)
	return nil
}

func (s *Log) prunePendingLocked() {
	kept := s.pending[:0]
	for _, pm := range s.pending {
		if !pm.done {
			kept = append(kept, pm)
		}
	}
	s.pending = kept
}

func (s *Log) exposedSpoolLocked() string {
	if s.exposeSpool {
		return s.spoolPath
	}
	return ""
}

func (s *Log) activeCountLocked() int {
	n := 0
	for _, w := range s.watches {
		if w.active {
			n++
		}
	}
	return n
}

// pruneDoneWatchesLocked bounds the number of finished once watches kept for
// list/stats display, so long-running sessions cannot grow the map forever.
func (s *Log) pruneDoneWatchesLocked() {
	var done []*streamWatch
	for _, w := range s.watches {
		if !w.active {
			done = append(done, w)
		}
	}
	if len(done) <= streamMaxDoneWatches {
		return
	}
	sort.Slice(done, func(i, j int) bool { return done[i].doneGen < done[j].doneGen })
	for _, w := range done[:len(done)-streamMaxDoneWatches] {
		delete(s.watches, w.id)
	}
}

func (s *Log) ActiveWatchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeCountLocked()
}

func (s *Log) AddWatch(req WatchReq) (WatchSummary, error) {
	if req.Pattern == "" && !req.OnExit {
		return WatchSummary{}, fmt.Errorf("pattern or on_exit is required")
	}
	var re, excludeRe *regexp.Regexp
	var err error
	if req.Pattern != "" {
		re, err = regexp.Compile(req.Pattern)
		if err != nil {
			return WatchSummary{}, fmt.Errorf("pattern: %w", err)
		}
	}
	if req.Exclude != "" {
		excludeRe, err = regexp.Compile(req.Exclude)
		if err != nil {
			return WatchSummary{}, fmt.Errorf("exclude: %w", err)
		}
	}
	mode := req.Mode
	if mode == "" {
		mode = "once"
	}
	if mode != "once" && mode != "continuous" {
		return WatchSummary{}, fmt.Errorf("mode must be once or continuous")
	}
	wake := req.Wake
	if wake == "" {
		wake = "turn"
	}
	if wake != "turn" && wake != "passive" {
		return WatchSummary{}, fmt.Errorf("wake must be turn or passive")
	}
	cb := req.ContextBefore
	if cb < 0 {
		cb = 0
	}
	if cb > MaxContext {
		cb = MaxContext
	}
	ca := req.ContextAfter
	if ca < 0 {
		ca = 0
	}
	if ca > MaxContext {
		ca = MaxContext
	}
	cool := req.CooldownMs
	if cool <= 0 {
		cool = streamDefaultCoolMs
	}
	if cool < MinCoolMs {
		cool = MinCoolMs
	}
	if cool > MaxCoolMs {
		cool = MaxCoolMs
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return WatchSummary{}, fmt.Errorf("stream closed")
	}
	if s.exited {
		return WatchSummary{}, fmt.Errorf("terminal has already exited")
	}
	if s.activeCountLocked() >= streamMaxWatches {
		return WatchSummary{}, fmt.Errorf("too many active watches (max %d); remove or clear one first", streamMaxWatches)
	}
	s.watchSeq++
	id := fmt.Sprintf("w%d", s.watchSeq)
	w := &streamWatch{
		id:            id,
		label:         strings.TrimSpace(req.Label),
		pattern:       req.Pattern,
		re:            re,
		exclude:       req.Exclude,
		excludeRe:     excludeRe,
		onExit:        req.OnExit,
		mode:          mode,
		wake:          wake,
		contextBefore: cb,
		contextAfter:  ca,
		cooldownMs:    cool,
		active:        true,
	}
	s.watches[id] = w
	return summaryOf(w), nil
}

// A match waiting for context is still cancellable, even for a once watch
// that has already disarmed itself. An empty id withdraws all pending matches.
func (s *Log) cancelPendingLocked(id string) {
	for _, pm := range s.pending {
		if id == "" || pm.event.WatchID == id {
			pm.done = true
			pm.timer.Stop()
		}
	}
	s.prunePendingLocked()
}

func (s *Log) RemoveWatch(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.watches[strings.TrimSpace(id)]
	if !ok {
		return false
	}
	w.active = false
	if w.cooldownTimer != nil {
		w.cooldownTimer.Stop()
		w.cooldownTimer = nil
	}
	w.cooldownGen++
	w.coalesced = 0
	s.cancelPendingLocked(w.id)
	delete(s.watches, w.id)
	return true
}

func (s *Log) ClearWatches() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelPendingLocked("")
	n := len(s.watches)
	for _, w := range s.watches {
		w.active = false
		if w.cooldownTimer != nil {
			w.cooldownTimer.Stop()
			w.cooldownTimer = nil
		}
		w.cooldownGen++
		w.coalesced = 0
	}
	s.watches = make(map[string]*streamWatch)
	return n
}

func (s *Log) ListWatches() []WatchSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]WatchSummary, 0, len(s.watches))
	for _, w := range s.watches {
		out = append(out, summaryOf(w))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func summaryOf(w *streamWatch) WatchSummary {
	return WatchSummary{
		ID:            w.id,
		Label:         w.label,
		Pattern:       w.pattern,
		Exclude:       w.exclude,
		OnExit:        w.onExit,
		Mode:          w.mode,
		Wake:          w.wake,
		Active:        w.active,
		Hits:          w.hits,
		ContextBefore: w.contextBefore,
		ContextAfter:  w.contextAfter,
		CooldownMs:    w.cooldownMs,
	}
}

func (s *Log) NotifyExit(code int) {
	var emit []Event
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return
	}
	emit = append(emit, s.flushLocked()...)
	s.flushSpoolLocked()
	s.exited = true
	s.exitCode = code

	// Flush pending after-context match events.
	for _, pm := range s.pending {
		if pm.done {
			continue
		}
		pm.done = true
		if pm.timer != nil {
			pm.timer.Stop()
		}
		pm.event.TotalLines = s.nextSeq
		emit = append(emit, pm.event)
	}
	s.pending = nil

	// Flush coalesced continuous hits and emit exit notifications.
	var exitEvents []Event
	for _, w := range s.watches {
		if w.cooldownTimer != nil {
			w.cooldownTimer.Stop()
			w.cooldownTimer = nil
		}
		w.cooldownGen++
		w.cooling = false
		if w.coalesced > 0 && w.active {
			emit = append(emit, Event{
				WatchID:    w.id,
				Label:      w.label,
				Session:    s.sessionID,
				Kind:       "match",
				Pattern:    w.pattern,
				Seq:        w.latestSeq,
				Line:       w.latestLine,
				Before:     w.latestBefore,
				Coalesced:  w.coalesced,
				TotalLines: s.nextSeq,
				SpoolPath:  s.exposedSpoolLocked(),
				Wake:       w.wake,
				Timestamp:  time.Now().UnixMilli(),
			})
			w.coalesced = 0
		}
		if w.active && w.onExit {
			c := code
			exitEvents = append(exitEvents, Event{
				WatchID:    w.id,
				Label:      w.label,
				Session:    s.sessionID,
				Kind:       "exit",
				Pattern:    w.pattern,
				TotalLines: s.nextSeq,
				ExitCode:   &c,
				SpoolPath:  s.exposedSpoolLocked(),
				Wake:       w.wake,
				Timestamp:  time.Now().UnixMilli(),
			})
		}
		w.active = false
	}
	emit = append(emit, exitEvents...)
	for i := range emit {
		emit[i].RemainingActive = 0
	}
	s.mu.Unlock()
	s.emitAll(emit)
}

func (s *Log) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.stopFlushLocked()
	s.cancelPendingLocked("")
	s.pending = nil
	for _, w := range s.watches {
		w.active = false
		if w.cooldownTimer != nil {
			w.cooldownTimer.Stop()
			w.cooldownTimer = nil
		}
		w.cooldownGen++
	}
	spool := s.spool
	s.flushSpoolLocked()
	s.spool = nil
	s.spoolBuf = nil
	path := s.spoolPath
	keep := s.keepSpool
	s.mu.Unlock()

	if spool != nil {
		_ = spool.Close()
	}
	if !keep && path != "" {
		_ = os.Remove(path)
	}
}

func (s *Log) emitAll(events []Event) {
	if s.onEvent == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		s.onEvent(ev)
	}
}

func clipStreamLine(sl Line) Line {
	return Line{Seq: sl.Seq, Time: sl.Time, Text: clipRunes(sl.Text, streamMaxEventRunes)}
}

func clipRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "…"
}

func (s *Log) Query(req QueryReq) (string, error) {
	mode := req.Mode
	if mode == "" {
		mode = "tail"
	}
	var re, excludeRe *regexp.Regexp
	var err error
	if req.Pattern != "" {
		re, err = regexp.Compile(req.Pattern)
		if err != nil {
			return "", fmt.Errorf("pattern: %w", err)
		}
	}
	if req.Exclude != "" {
		excludeRe, err = regexp.Compile(req.Exclude)
		if err != nil {
			return "", fmt.Errorf("exclude: %w", err)
		}
	}
	if mode == "search" && re == nil {
		return "", fmt.Errorf("pattern is required for search mode")
	}
	limit := req.Limit
	if limit <= 0 {
		if mode == "search" {
			limit = streamDefaultSearch
		} else {
			limit = streamDefaultTail
		}
	}
	if limit > MaxQueryLimit {
		limit = MaxQueryLimit
	}
	ctxLines := req.Context
	if ctxLines < 0 {
		ctxLines = 0
	}
	if ctxLines > MaxContext {
		ctxLines = MaxContext
	}

	s.mu.Lock()
	if mode != "stats" {
		s.flushSpoolLocked()
	}
	total := s.nextSeq
	bytes := s.bytes
	exited := s.exited
	exitCode := s.exitCode
	ringLen := s.ringLen
	ringFirst := total - int64(ringLen) + 1
	if ringLen == 0 {
		ringFirst = 1
	}
	spoolPath := s.spoolPath
	exposeSpool := s.exposeSpool
	spoolTruncated := s.spoolTruncated
	watches := make([]WatchSummary, 0, len(s.watches))
	for _, w := range s.watches {
		watches = append(watches, summaryOf(w))
	}
	toReq := req.ToLine
	if toReq <= 0 || toReq > total {
		toReq = total
	}
	// Copy only the ring window this query can touch, and only copy the spool
	// index when the requested range may actually reach evicted lines.
	ringCopyFirst := ringFirst
	var ringCopy []Line
	if mode != "stats" && ringLen > 0 && total > 0 {
		start := ringFirst
		if mode == "tail" && re == nil && excludeRe == nil {
			start = max(ringFirst, max(int64(1), req.FromLine, toReq-int64(limit)+1))
		}
		if start <= total {
			n := int(total - start + 1)
			ringCopy = make([]Line, n)
			ringCopyFirst = start
			base := int(start - ringFirst)
			for i := 0; i < n; i++ {
				ringCopy[i] = s.ring[(s.ringStart+base+i)%streamRingCap]
			}
		}
	}
	var indexCopy []indexEntry
	if spoolPath != "" && mode != "stats" {
		needSpool := false
		switch mode {
		case "slice", "search":
			needSpool = max(int64(1), req.FromLine) < ringFirst
		case "tail":
			effFrom := max(int64(1), req.FromLine)
			if re == nil && excludeRe == nil {
				effFrom = max(effFrom, toReq-int64(limit)+1)
			}
			needSpool = effFrom < ringFirst
		}
		if needSpool {
			indexCopy = append([]indexEntry(nil), s.spoolIndex...)
		}
	}
	s.mu.Unlock()
	sort.Slice(watches, func(i, j int) bool { return watches[i].ID < watches[j].ID })

	readRange := func(from, to int64, fn func(Line) bool) error {
		if total == 0 || from > to || from > total {
			return nil
		}
		if from < 1 {
			from = 1
		}
		if to <= 0 || to > total {
			to = total
		}
		// Read only evicted lines from disk. The spool may have stopped
		// growing while newer lines are still available in memory.
		if from < ringFirst && spoolPath != "" {
			more := true
			err := scanSpoolFile(spoolPath, indexCopy, from, min(to, ringFirst-1), func(sl Line) bool {
				more = fn(sl)
				return more
			})
			if err != nil || !more {
				return err
			}
		}
		end := ringCopyFirst + int64(len(ringCopy)) - 1
		for seq := max(from, ringCopyFirst); seq <= to && seq <= end; seq++ {
			if !fn(ringCopy[seq-ringCopyFirst]) {
				break
			}
		}
		return nil
	}

	switch mode {
	case "stats":
		var b strings.Builder
		status := "running"
		if exited {
			status = fmt.Sprintf("exited (code %d)", exitCode)
		}
		fmt.Fprintf(&b, "session %s · %s\n", s.sessionID, status)
		fmt.Fprintf(&b, "total_lines: %d · bytes: %d\n", total, bytes)
		if ringLen > 0 {
			fmt.Fprintf(&b, "ring: L%d..L%d (%d lines)\n", ringFirst, total, ringLen)
		} else {
			b.WriteString("ring: empty\n")
		}
		if exposeSpool && spoolPath != "" {
			fmt.Fprintf(&b, "spool: %s\n", spoolPath)
		}
		if spoolTruncated {
			b.WriteString("spool_truncated: true (reached 128 MiB cap; ring buffer still active)\n")
		}
		activeCount := 0
		for _, w := range watches {
			if w.Active {
				activeCount++
			}
		}
		fmt.Fprintf(&b, "watches: %d active / %d total\n", activeCount, len(watches))
		for _, w := range watches {
			state := "done"
			if w.Active {
				state = "active"
			}
			label := w.Label
			if label == "" {
				label = w.Pattern
				if label == "" && w.OnExit {
					label = "on_exit"
				}
			}
			fmt.Fprintf(&b, "  - %s [%s · %s · wake=%s · hits=%d] %s\n", w.ID, state, w.Mode, w.Wake, w.Hits, label)
		}
		return strings.TrimRight(b.String(), "\n"), nil

	case "tail":
		if total == 0 {
			return "(empty stream)", nil
		}
		var matched []Line
		from, to := max(int64(1), req.FromLine), req.ToLine
		if to <= 0 || to > total {
			to = total
		}
		if re == nil && excludeRe == nil {
			from = max(from, to-int64(limit)+1)
			err = readRange(from, to, func(sl Line) bool {
				matched = append(matched, sl)
				return true
			})
			if err != nil {
				return "", err
			}
		} else {
			// Scan backwards in bounded chunks so tail-with-pattern does not
			// walk the whole stream when the newest matches sit near the end.
			const chunk = int64(streamTailScanChunk)
			var collected []Line
			for chunkTo := to; chunkTo >= from && len(collected) < limit; {
				chunkFrom := max(from, chunkTo-chunk+1)
				var chunkHits []Line
				if err := readRange(chunkFrom, chunkTo, func(sl Line) bool {
					if excludeRe != nil && excludeRe.MatchString(sl.Text) {
						return true
					}
					if re != nil && !re.MatchString(sl.Text) {
						return true
					}
					chunkHits = append(chunkHits, sl)
					if len(chunkHits) > limit {
						chunkHits = chunkHits[len(chunkHits)-limit:]
					}
					return true
				}); err != nil {
					return "", err
				}
				if len(chunkHits) > 0 {
					collected = append(chunkHits, collected...)
					if len(collected) > limit {
						collected = collected[len(collected)-limit:]
					}
				}
				chunkTo = chunkFrom - 1
			}
			matched = collected
		}
		if len(matched) == 0 {
			return fmt.Sprintf("(no matching lines; total_lines=%d)", total), nil
		}
		return formatLinesBounded(matched, total, spoolTruncated, "tail"), nil

	case "slice":
		if total == 0 {
			return "(empty stream)", nil
		}
		from := req.FromLine
		if from < 1 {
			from = 1
		}
		if from > total {
			return fmt.Sprintf("(from_line %d exceeds total_lines %d)", from, total), nil
		}
		to := req.ToLine
		if to <= 0 || to > total {
			to = total
		}
		var out []Line
		err = readRange(from, to, func(sl Line) bool {
			if excludeRe != nil && excludeRe.MatchString(sl.Text) {
				return true
			}
			out = append(out, sl)
			return len(out) < limit
		})
		if err != nil {
			return "", err
		}
		if len(out) == 0 {
			return fmt.Sprintf("(no matching lines in L%d..L%d; total_lines=%d)", from, to, total), nil
		}
		return formatLinesBounded(out, total, spoolTruncated, "slice"), nil

	case "search":
		if total == 0 {
			return "(empty stream)", nil
		}
		from := req.FromLine
		if from < 1 {
			from = 1
		}
		to := req.ToLine
		if to <= 0 || to > total {
			to = total
		}
		type searchHit struct {
			lines []Line
			match int64
		}
		type activeSearchHit struct {
			hit    searchHit
			remain int
		}
		var hits []searchHit
		totalMatches := 0
		var beforeBuf []Line
		var active []activeSearchHit

		err = readRange(from, to, func(sl Line) bool {
			// Extend every still-open hit with this line as after-context;
			// hits can overlap or sit on adjacent lines.
			if len(active) > 0 {
				kept := active[:0]
				for i := range active {
					active[i].hit.lines = append(active[i].hit.lines, sl)
					active[i].remain--
					if active[i].remain <= 0 {
						hits = append(hits, active[i].hit)
					} else {
						kept = append(kept, active[i])
					}
				}
				// Clear the tail so finalized hits can be garbage-collected.
				for i := len(kept); i < len(active); i++ {
					active[i] = activeSearchHit{}
				}
				active = kept
			}
			isMatch := re.MatchString(sl.Text) && (excludeRe == nil || !excludeRe.MatchString(sl.Text))
			if isMatch {
				totalMatches++
				if totalMatches <= limit {
					h := searchHit{match: sl.Seq}
					h.lines = append(h.lines, beforeBuf...)
					h.lines = append(h.lines, sl)
					if ctxLines > 0 {
						active = append(active, activeSearchHit{hit: h, remain: ctxLines})
					} else {
						hits = append(hits, h)
					}
				}
			}
			if ctxLines > 0 {
				beforeBuf = append(beforeBuf, sl)
				if len(beforeBuf) > ctxLines {
					beforeBuf = beforeBuf[len(beforeBuf)-ctxLines:]
				}
			}
			return true
		})
		if err != nil {
			return "", err
		}
		for _, ah := range active {
			hits = append(hits, ah.hit)
		}
		if totalMatches == 0 {
			return fmt.Sprintf("(0 matches for %q in L%d..L%d; total_lines=%d)", req.Pattern, from, to, total), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d match(es) for %q (showing %d, total_lines=%d)\n", totalMatches, req.Pattern, len(hits), total)
		truncated := false
		clippedAny := false
		var lastSeq int64
	writeHits:
		for i, h := range hits {
			if i > 0 {
				if b.Len()+4 > streamMaxQueryOutput {
					truncated = true
					break
				}
				b.WriteString("---\n")
			}
			for _, sl := range h.lines {
				mark := " "
				if sl.Seq == h.match {
					mark = ">"
				}
				prefix := fmt.Sprintf("%s L%d: ", mark, sl.Seq)
				budget := streamMaxQueryOutput - b.Len()
				if len(prefix)+len(sl.Text)+1 <= budget {
					b.WriteString(prefix)
					b.WriteString(sl.Text)
					b.WriteByte('\n')
					lastSeq = sl.Seq
					continue
				}
				note := fmt.Sprintf("… (line truncated, %d bytes)", len(sl.Text))
				avail := budget - len(prefix) - len(note) - 2
				if avail > streamMaxClippedLine {
					avail = streamMaxClippedLine
				}
				text := truncateUTF8(sl.Text, avail)
				if text == "" {
					truncated = true
					break writeHits
				}
				b.WriteString(prefix)
				b.WriteString(text)
				b.WriteByte(' ')
				b.WriteString(note)
				b.WriteByte('\n')
				lastSeq = sl.Seq
				clippedAny = true
			}
		}
		if truncated {
			fromHint := lastSeq + 1
			if fromHint < from {
				fromHint = from
			}
			fmt.Fprintf(&b, "… output truncated at ~32 KiB; call shell_query(mode=\"slice\", from_line=%d)", fromHint)
		} else {
			if clippedAny {
				if note := "… note: long lines were clipped to fit the output limit"; b.Len()+len(note) <= streamMaxQueryOutput {
					b.WriteString(note)
					b.WriteByte('\n')
				}
			}
			if spoolTruncated && b.Len()+len("… note: disk spool reached 128 MiB cap") <= streamMaxQueryOutput {
				b.WriteString("… note: disk spool reached 128 MiB cap\n")
			}
		}
		return strings.TrimRight(b.String(), "\n"), nil

	default:
		return "", fmt.Errorf("unknown query mode %q", mode)
	}
}

func formatLinesBounded(lines []Line, total int64, spoolTruncated bool, label string) string {
	var b strings.Builder
	first := lines[0].Seq
	last := lines[len(lines)-1].Seq
	fmt.Fprintf(&b, "[%s L%d..L%d of %d]\n", label, first, last, total)
	truncated := false
	clippedAny := false
	shownLast := first - 1
	for _, sl := range lines {
		prefix := fmt.Sprintf("L%d: ", sl.Seq)
		budget := streamMaxQueryOutput - b.Len()
		if len(prefix)+len(sl.Text)+1 <= budget {
			b.WriteString(prefix)
			b.WriteString(sl.Text)
			b.WriteByte('\n')
			shownLast = sl.Seq
			continue
		}
		// A single very long line must not stall the output: emit a bounded
		// UTF-8-safe prefix plus a truncation marker, then advance.
		note := fmt.Sprintf("… (line truncated, %d bytes)", len(sl.Text))
		avail := budget - len(prefix) - len(note) - 2
		if avail > streamMaxClippedLine {
			avail = streamMaxClippedLine
		}
		text := truncateUTF8(sl.Text, avail)
		if text == "" {
			truncated = true
			break
		}
		b.WriteString(prefix)
		b.WriteString(text)
		b.WriteByte(' ')
		b.WriteString(note)
		b.WriteByte('\n')
		shownLast = sl.Seq
		clippedAny = true
	}
	if truncated {
		fmt.Fprintf(&b, "… output truncated at ~32 KiB; call shell_query(mode=\"slice\", from_line=%d)", shownLast+1)
	} else {
		if clippedAny {
			if note := "… note: long lines were clipped to fit the output limit"; b.Len()+len(note) <= streamMaxQueryOutput {
				b.WriteString(note)
				b.WriteByte('\n')
			}
		}
		if spoolTruncated && b.Len()+len("… note: disk spool reached 128 MiB cap") <= streamMaxQueryOutput {
			b.WriteString("… note: disk spool reached 128 MiB cap\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// truncateUTF8 returns at most maxBytes of s without splitting a UTF-8 rune.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

func scanSpoolFile(path string, index []indexEntry, from, to int64, fn func(Line) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open spool file: %w", err)
	}
	defer f.Close()

	startSeq := int64(1)
	startOffset := int64(0)
	for i := len(index) - 1; i >= 0; i-- {
		if index[i].seq <= from {
			startSeq = index[i].seq
			startOffset = index[i].offset
			break
		}
	}
	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return fmt.Errorf("seek spool file: %w", err)
		}
	}
	r := bufio.NewReaderSize(f, 64<<10)
	seq := startSeq
	for seq <= to {
		line, err := r.ReadString('\n')
		if len(line) > 0 {
			text := strings.TrimSuffix(line, "\n")
			if seq >= from {
				if !fn(Line{Seq: seq, Text: text}) {
					return nil
				}
			}
			seq++
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("read spool file: %w", err)
		}
	}
	return nil
}

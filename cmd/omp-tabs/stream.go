package main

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
	streamPartialFlush   = 250 * time.Millisecond
	streamIndexStep      = 64
	streamMaxSpoolBytes  = 128 << 20
	streamMaxWatches     = 16
	streamAfterWait      = 250 * time.Millisecond
	streamMaxQueryOutput = 32 << 10
	streamMaxEventRunes  = 500
	streamDefaultTail    = 50
	streamDefaultSearch  = 30
	streamMaxQueryLimit  = 500
	streamMaxContext     = 10
	streamDefaultCoolMs  = 1500
	streamMinCoolMs      = 200
	streamMaxCoolMs      = 60000
	streamMaxPendingEv   = 128
)

type streamLine struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"-"`
	Text string    `json:"text"`
}

type watchEvent struct {
	WatchID         string       `json:"watch_id"`
	Label           string       `json:"label,omitempty"`
	Session         string       `json:"session"`
	Kind            string       `json:"kind"` // "match" or "exit"
	Pattern         string       `json:"pattern,omitempty"`
	Seq             int64        `json:"seq,omitempty"`
	Line            string       `json:"line,omitempty"`
	Before          []streamLine `json:"before,omitempty"`
	After           []streamLine `json:"after,omitempty"`
	Coalesced       int          `json:"coalesced,omitempty"`
	TotalLines      int64        `json:"total_lines"`
	ExitCode        *int         `json:"exit_code,omitempty"`
	SpoolPath       string       `json:"spool_path,omitempty"`
	Wake            string       `json:"wake"` // "turn" or "passive"
	RemainingActive int          `json:"remaining_active"`
	Timestamp       int64        `json:"timestamp"`
}

type watchSummary struct {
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

type streamQueryReq struct {
	Mode     string
	Pattern  string
	Exclude  string
	FromLine int64
	ToLine   int64
	Limit    int
	Context  int
}

type watchAddReq struct {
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
	event     watchEvent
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

	cooling       bool
	cooldownTimer *time.Timer
	cooldownGen   int64
	coalesced     int
	latestSeq     int64
	latestLine    string
	latestBefore  []streamLine
}

type streamLog struct {
	sessionID   string
	keepSpool   bool
	exposeSpool bool
	onEvent     func(watchEvent)

	mu             sync.Mutex
	partial        []byte
	flushTimer     *time.Timer
	flushGen       int64
	ring           []streamLine
	ringStart      int
	ringLen        int
	nextSeq        int64 // total committed lines (1-based last seq)
	bytes          int64
	spoolPath      string
	spool          *os.File
	spoolOffset    int64
	spoolTruncated bool
	spoolIndex     []indexEntry

	watches  map[string]*streamWatch
	watchSeq int
	pending  []*pendingMatch

	exited   bool
	exitCode int
	closed   bool
}

func newStreamLog(sessionID, spoolPath string, keepSpool, exposeSpool bool, onEvent func(watchEvent)) (*streamLog, error) {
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
	return &streamLog{
		sessionID:   sessionID,
		keepSpool:   keepSpool,
		exposeSpool: exposeSpool,
		onEvent:     onEvent,
		ring:        make([]streamLine, streamRingCap),
		spoolPath:   actualPath,
		spool:       f,
		spoolIndex:  []indexEntry{{seq: 1, offset: 0}},
		watches:     make(map[string]*streamWatch),
	}, nil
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

func (s *streamLog) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var emit []watchEvent
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return len(p), nil
	}
	s.bytes += int64(len(p))
	for _, b := range p {
		if b == '\n' {
			raw := s.partial
			s.partial = s.partial[:0]
			emit = append(emit, s.commitLocked(raw)...)
			continue
		}
		s.partial = append(s.partial, b)
		if len(s.partial) >= streamPartialCap {
			raw := append([]byte(nil), s.partial...)
			s.partial = s.partial[:0]
			emit = append(emit, s.commitLocked(raw)...)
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

func (s *streamLog) Flush() {
	var emit []watchEvent
	s.mu.Lock()
	emit = s.flushLocked()
	s.mu.Unlock()
	s.emitAll(emit)
}

func (s *streamLog) flushLocked() []watchEvent {
	s.stopFlushLocked()
	if s.closed || len(s.partial) == 0 {
		return nil
	}
	raw := append([]byte(nil), s.partial...)
	s.partial = s.partial[:0]
	return s.commitLocked(raw)
}

func (s *streamLog) scheduleFlushLocked() {
	if s.flushTimer != nil {
		s.flushTimer.Stop()
	}
	s.flushGen++
	gen := s.flushGen
	s.flushTimer = time.AfterFunc(streamPartialFlush, func() {
		var emit []watchEvent
		s.mu.Lock()
		if !s.closed && s.flushGen == gen && len(s.partial) > 0 {
			emit = s.flushLocked()
		}
		s.mu.Unlock()
		s.emitAll(emit)
	})
}

func (s *streamLog) stopFlushLocked() {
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
	// Strip non-tab control characters.
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r == '\t' || (r >= 0x20 && r != 0x7f) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *streamLog) commitLocked(raw []byte) []watchEvent {
	text := cleanStreamLine(raw)
	s.nextSeq++
	sl := streamLine{Seq: s.nextSeq, Time: time.Now(), Text: text}

	// Write into memory ring buffer.
	if s.ringLen < streamRingCap {
		idx := (s.ringStart + s.ringLen) % streamRingCap
		s.ring[idx] = sl
		s.ringLen++
	} else {
		s.ring[s.ringStart] = sl
		s.ringStart = (s.ringStart + 1) % streamRingCap
	}

	// Write into disk spool with 1:1 line numbering.
	if s.spool != nil && !s.spoolTruncated {
		lineBytes := text + "\n"
		if s.spoolOffset+int64(len(lineBytes)) > streamMaxSpoolBytes {
			s.spoolTruncated = true
		} else {
			if (sl.Seq-1)%streamIndexStep == 0 && sl.Seq > 1 {
				s.spoolIndex = append(s.spoolIndex, indexEntry{seq: sl.Seq, offset: s.spoolOffset})
			}
			if n, err := s.spool.WriteString(lineBytes); err == nil {
				s.spoolOffset += int64(n)
			} else {
				s.spoolTruncated = true
			}
		}
	}

	var emit []watchEvent
	// Feed pending after-context captures first.
	emit = append(emit, s.feedPendingLocked(sl)...)
	// Evaluate active watches against the newly committed line.
	emit = append(emit, s.evalWatchesLocked(sl)...)
	return emit
}

func (s *streamLog) feedPendingLocked(sl streamLine) []watchEvent {
	if len(s.pending) == 0 {
		return nil
	}
	var emit []watchEvent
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

func (s *streamLog) ringBeforeLocked(seq int64, n int) []streamLine {
	if n <= 0 || s.ringLen == 0 {
		return nil
	}
	var out []streamLine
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

func (s *streamLog) ringGetLocked(seq int64) (streamLine, bool) {
	if s.ringLen == 0 {
		return streamLine{}, false
	}
	first := s.nextSeq - int64(s.ringLen) + 1
	if seq < first || seq > s.nextSeq {
		return streamLine{}, false
	}
	pos := (s.ringStart + int(seq-first)) % streamRingCap
	return s.ring[pos], true
}

func (s *streamLog) evalWatchesLocked(sl streamLine) []watchEvent {
	if len(s.watches) == 0 {
		return nil
	}
	var emit []watchEvent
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

func (s *streamLog) startCooldownLocked(w *streamWatch) {
	if w.cooldownTimer != nil {
		w.cooldownTimer.Stop()
	}
	w.cooldownGen++
	gen := w.cooldownGen
	dur := time.Duration(w.cooldownMs) * time.Millisecond
	w.cooldownTimer = time.AfterFunc(dur, func() {
		var emit []watchEvent
		s.mu.Lock()
		if !s.closed && w.cooldownGen == gen {
			if w.coalesced > 0 && w.active {
				ev := watchEvent{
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

func (s *streamLog) makeMatchEventLocked(w *streamWatch, sl streamLine, before []streamLine, coalesced int) watchEvent {
	return watchEvent{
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

func (s *streamLog) scheduleAfterLocked(ev watchEvent, after int) []watchEvent {
	if after <= 0 {
		return []watchEvent{ev}
	}
	pm := &pendingMatch{
		event:     ev,
		targetSeq: ev.Seq + int64(after),
	}
	pm.timer = time.AfterFunc(streamAfterWait, func() {
		var emit []watchEvent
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

func (s *streamLog) prunePendingLocked() {
	kept := s.pending[:0]
	for _, pm := range s.pending {
		if !pm.done {
			kept = append(kept, pm)
		}
	}
	s.pending = kept
}

func (s *streamLog) exposedSpoolLocked() string {
	if s.exposeSpool {
		return s.spoolPath
	}
	return ""
}

func (s *streamLog) activeCountLocked() int {
	n := 0
	for _, w := range s.watches {
		if w.active {
			n++
		}
	}
	return n
}

func (s *streamLog) ActiveWatchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeCountLocked()
}

func (s *streamLog) AddWatch(req watchAddReq) (watchSummary, error) {
	if req.Pattern == "" && !req.OnExit {
		return watchSummary{}, fmt.Errorf("pattern or on_exit is required")
	}
	var re, excludeRe *regexp.Regexp
	var err error
	if req.Pattern != "" {
		re, err = regexp.Compile(req.Pattern)
		if err != nil {
			return watchSummary{}, fmt.Errorf("pattern: %w", err)
		}
	}
	if req.Exclude != "" {
		excludeRe, err = regexp.Compile(req.Exclude)
		if err != nil {
			return watchSummary{}, fmt.Errorf("exclude: %w", err)
		}
	}
	mode := req.Mode
	if mode == "" {
		mode = "once"
	}
	if mode != "once" && mode != "continuous" {
		return watchSummary{}, fmt.Errorf("mode must be once or continuous")
	}
	wake := req.Wake
	if wake == "" {
		wake = "turn"
	}
	if wake != "turn" && wake != "passive" {
		return watchSummary{}, fmt.Errorf("wake must be turn or passive")
	}
	cb := req.ContextBefore
	if cb < 0 {
		cb = 0
	}
	if cb > streamMaxContext {
		cb = streamMaxContext
	}
	ca := req.ContextAfter
	if ca < 0 {
		ca = 0
	}
	if ca > streamMaxContext {
		ca = streamMaxContext
	}
	cool := req.CooldownMs
	if cool <= 0 {
		cool = streamDefaultCoolMs
	}
	if cool < streamMinCoolMs {
		cool = streamMinCoolMs
	}
	if cool > streamMaxCoolMs {
		cool = streamMaxCoolMs
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return watchSummary{}, fmt.Errorf("stream closed")
	}
	if s.exited {
		return watchSummary{}, fmt.Errorf("terminal has already exited")
	}
	if s.activeCountLocked() >= streamMaxWatches {
		return watchSummary{}, fmt.Errorf("too many active watches (max %d); remove or clear one first", streamMaxWatches)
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
	return watchSummaryOf(w), nil
}

// A match waiting for context is still cancellable, even for a once watch
// that has already disarmed itself. An empty id withdraws all pending matches.
func (s *streamLog) cancelPendingLocked(id string) {
	for _, pm := range s.pending {
		if id == "" || pm.event.WatchID == id {
			pm.done = true
			pm.timer.Stop()
		}
	}
	s.prunePendingLocked()
}

func (s *streamLog) RemoveWatch(id string) bool {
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

func (s *streamLog) ClearWatches() int {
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

func (s *streamLog) ListWatches() []watchSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]watchSummary, 0, len(s.watches))
	for _, w := range s.watches {
		out = append(out, watchSummaryOf(w))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func watchSummaryOf(w *streamWatch) watchSummary {
	return watchSummary{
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

func (s *streamLog) NotifyExit(code int) {
	var emit []watchEvent
	s.mu.Lock()
	if s.exited {
		s.mu.Unlock()
		return
	}
	emit = append(emit, s.flushLocked()...)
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
	var exitEvents []watchEvent
	for _, w := range s.watches {
		if w.cooldownTimer != nil {
			w.cooldownTimer.Stop()
			w.cooldownTimer = nil
		}
		w.cooldownGen++
		w.cooling = false
		if w.coalesced > 0 && w.active {
			emit = append(emit, watchEvent{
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
			exitEvents = append(exitEvents, watchEvent{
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

func (s *streamLog) Close() {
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
	s.spool = nil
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

func (s *streamLog) emitAll(events []watchEvent) {
	if s.onEvent == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		s.onEvent(ev)
	}
}

func clipStreamLine(sl streamLine) streamLine {
	return streamLine{Seq: sl.Seq, Time: sl.Time, Text: clipRunes(sl.Text, streamMaxEventRunes)}
}

func clipRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "…"
}

func (s *streamLog) Query(req streamQueryReq) (string, error) {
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
	if limit > streamMaxQueryLimit {
		limit = streamMaxQueryLimit
	}
	ctxLines := req.Context
	if ctxLines < 0 {
		ctxLines = 0
	}
	if ctxLines > streamMaxContext {
		ctxLines = streamMaxContext
	}

	s.mu.Lock()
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
	indexCopy := append([]indexEntry(nil), s.spoolIndex...)
	watches := make([]watchSummary, 0, len(s.watches))
	for _, w := range s.watches {
		watches = append(watches, watchSummaryOf(w))
	}
	var ringCopy []streamLine
	if ringLen > 0 {
		ringCopy = make([]streamLine, ringLen)
		for i := 0; i < ringLen; i++ {
			ringCopy[i] = s.ring[(s.ringStart+i)%streamRingCap]
		}
	}
	s.mu.Unlock()
	sort.Slice(watches, func(i, j int) bool { return watches[i].ID < watches[j].ID })

	readRange := func(from, to int64, fn func(streamLine) bool) error {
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
			err := scanSpoolFile(spoolPath, indexCopy, from, min(to, ringFirst-1), func(sl streamLine) bool {
				more = fn(sl)
				return more
			})
			if err != nil || !more {
				return err
			}
		}
		for seq := max(from, ringFirst); seq <= to; seq++ {
			if !fn(ringCopy[seq-ringFirst]) {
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
		var matched []streamLine
		from, to := max(int64(1), req.FromLine), req.ToLine
		if to <= 0 || to > total {
			to = total
		}
		if re == nil && excludeRe == nil {
			from = max(from, to-int64(limit)+1)
			err = readRange(from, to, func(sl streamLine) bool {
				matched = append(matched, sl)
				return true
			})
			if err != nil {
				return "", err
			}
		} else {
			var all []streamLine
			err = readRange(from, to, func(sl streamLine) bool {
				if excludeRe != nil && excludeRe.MatchString(sl.Text) {
					return true
				}
				if re != nil && !re.MatchString(sl.Text) {
					return true
				}
				all = append(all, sl)
				if len(all) > limit {
					all = all[len(all)-limit:]
				}
				return true
			})
			if err != nil {
				return "", err
			}
			matched = all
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
		var out []streamLine
		err = readRange(from, to, func(sl streamLine) bool {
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
			lines []streamLine
			match int64
		}
		var hits []searchHit
		totalMatches := 0
		var beforeBuf []streamLine
		var activeHit *searchHit
		afterRemain := 0

		err = readRange(from, to, func(sl streamLine) bool {
			if activeHit != nil && afterRemain > 0 {
				activeHit.lines = append(activeHit.lines, sl)
				afterRemain--
				if afterRemain == 0 {
					hits = append(hits, *activeHit)
					activeHit = nil
				}
			}
			isMatch := re.MatchString(sl.Text) && (excludeRe == nil || !excludeRe.MatchString(sl.Text))
			if isMatch {
				totalMatches++
				if totalMatches <= limit {
					if activeHit != nil {
						hits = append(hits, *activeHit)
						activeHit = nil
					}
					h := searchHit{match: sl.Seq}
					h.lines = append(h.lines, beforeBuf...)
					h.lines = append(h.lines, sl)
					if ctxLines > 0 {
						activeHit = &h
						afterRemain = ctxLines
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
		if activeHit != nil {
			hits = append(hits, *activeHit)
		}
		if totalMatches == 0 {
			return fmt.Sprintf("(0 matches for %q in L%d..L%d; total_lines=%d)", req.Pattern, from, to, total), nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d match(es) for %q (showing %d, total_lines=%d)\n", totalMatches, req.Pattern, len(hits), total)
		truncated := false
		var lastSeq int64
		for i, h := range hits {
			if i > 0 {
				b.WriteString("---\n")
			}
			for _, sl := range h.lines {
				mark := " "
				if sl.Seq == h.match {
					mark = ">"
				}
				entry := fmt.Sprintf("%s L%d: %s\n", mark, sl.Seq, sl.Text)
				if b.Len()+len(entry) > streamMaxQueryOutput {
					truncated = true
					break
				}
				b.WriteString(entry)
				lastSeq = sl.Seq
			}
			if truncated {
				break
			}
		}
		if truncated {
			fmt.Fprintf(&b, "… output truncated at ~32 KiB; call shell_query(mode=\"slice\", from_line=%d)", lastSeq+1)
		} else if spoolTruncated {
			b.WriteString("… note: disk spool reached 128 MiB cap")
		}
		return strings.TrimRight(b.String(), "\n"), nil

	default:
		return "", fmt.Errorf("unknown query mode %q", mode)
	}
}

func formatLinesBounded(lines []streamLine, total int64, spoolTruncated bool, label string) string {
	var b strings.Builder
	first := lines[0].Seq
	last := lines[len(lines)-1].Seq
	fmt.Fprintf(&b, "[%s L%d..L%d of %d]\n", label, first, last, total)
	truncated := false
	shownLast := first - 1
	for _, sl := range lines {
		row := fmt.Sprintf("L%d: %s\n", sl.Seq, sl.Text)
		if b.Len()+len(row) > streamMaxQueryOutput {
			truncated = true
			break
		}
		b.WriteString(row)
		shownLast = sl.Seq
	}
	if truncated {
		fmt.Fprintf(&b, "… output truncated at ~32 KiB; call shell_query(mode=\"slice\", from_line=%d)", shownLast+1)
	} else if spoolTruncated {
		b.WriteString("… note: disk spool reached 128 MiB cap")
	}
	return strings.TrimRight(b.String(), "\n")
}

func scanSpoolFile(path string, index []indexEntry, from, to int64, fn func(streamLine) bool) error {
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
				if !fn(streamLine{Seq: seq, Text: text}) {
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

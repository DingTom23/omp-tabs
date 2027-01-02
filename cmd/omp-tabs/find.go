package main

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const findAction = -11

// findState is the compact search bar over a tab's scrollback and screen.
// It lives only while the bar is open and belongs to one tab.
type findState struct {
	tab           *tab
	query         string
	caseSensitive bool
	regex         bool
	matcher       *findMatcher
	matches       []findMatch
	current       int // index into matches, or -1 when there is none
	err           string
	stale         bool // tab content changed; rescan before painting or moving
	delta         int  // 0 drops the bottom viewport row for the bar, 1 the top
	caseFrom      int  // clickable "Aa" column span [from, to) in pane coordinates
	caseTo        int
	regexFrom     int // clickable ".*" column span [from, to) in pane coordinates
	regexTo       int
	hoverOpt      int // 0=none, 1=case, 2=regex
	matcherReady  bool
	matcherCase   bool
	matcherRegex  bool
	cache         scanCache
}

// findMatch is one hit in plain row text. row is an absolute index: a
// scrollback row, or scrollback length plus a screen row.
type findMatch struct {
	row        int
	start, end int // byte offsets in the plain row
	col, width int // display columns in the row
}

// findSpan is a hit in a single plain line, already placed on screen columns.
type findSpan struct {
	start, end int
	col, width int
}

// findMatcher compiles one query for plain lines. Literal matching is byte
// exact, or folding case rune by rune. Regex matching runs on Go's regexp.
type findMatcher struct {
	query string
	fold  bool
	re    *regexp.Regexp
	lit   []rune // query runes, compared with SimpleFold
	ascii []byte // folded literal needle when query is pure ASCII
	// Scratch buffers reused across rows of one scan.
	rs  []rune
	ats []int
}

func newFindMatcher(query string, caseSensitive, isRegex bool) (*findMatcher, error) {
	m := &findMatcher{query: query, fold: !caseSensitive}
	if query == "" {
		return m, nil
	}
	if isRegex {
		pattern := query
		if !caseSensitive {
			// A leading flag covers the whole pattern. A (?i:...) group
			// could be closed early by an unbalanced query like "a)|(b".
			pattern = "(?i)" + query
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, err
		}
		m.re = re
	} else if !caseSensitive {
		ascii := true
		for _, r := range query {
			m.lit = append(m.lit, r)
			if r >= utf8.RuneSelf {
				ascii = false
			}
		}
		if ascii {
			m.ascii = make([]byte, len(m.lit))
			for i, r := range m.lit {
				b := byte(r)
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				m.ascii[i] = b
			}
		}
	}
	return m, nil
}

// foldEqual reports whether two runes share a SimpleFold orbit, matching
// Go's regexp (?i) and strings.EqualFold.
func foldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

type findBound struct{ at, col int }

// findColumns maps byte boundaries to display columns. Grapheme clusters
// keep wide CJK characters and combining marks on their whole cells.
func findColumns(text string) []findBound {
	bounds := make([]findBound, 0, len(text)+1)
	col, at := 0, 0
	for rest := text; len(rest) > 0; {
		cluster, width := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if len(cluster) == 0 {
			break
		}
		bounds = append(bounds, findBound{at, col})
		at += len(cluster)
		rest = rest[len(cluster):]
		col += width
	}
	return append(bounds, findBound{at, col})
}

// colStart is the column where the grapheme containing byte off begins.
func colStart(bounds []findBound, off int) int {
	i := sort.Search(len(bounds), func(i int) bool { return bounds[i].at > off }) - 1
	if i < 0 {
		return 0
	}
	return bounds[i].col
}

// colEnd is the column after the grapheme containing byte off.
func colEnd(bounds []findBound, off int) int {
	i := sort.Search(len(bounds), func(i int) bool { return bounds[i].at >= off })
	if i >= len(bounds) {
		return bounds[len(bounds)-1].col
	}
	return bounds[i].col
}

func (m *findMatcher) literal(text string) [][2]int {
	var found [][2]int
	if m.query == "" {
		return found
	}
	for from := 0; from+len(m.query) <= len(text); {
		i := strings.Index(text[from:], m.query)
		if i < 0 {
			break
		}
		start := from + i
		end := start + len(m.query)
		found = append(found, [2]int{start, end})
		from = end
	}
	return found
}

func (m *findMatcher) folded(text string) [][2]int {
	var found [][2]int
	if len(m.lit) == 0 {
		return found
	}
	if m.ascii != nil {
		// An ASCII needle can only match ASCII letters or the few non-ASCII
		// runes in their simple-folding orbits (for example the Kelvin sign
		// for k and long s for s). Scan runes directly instead of building a
		// full rune slice and calling SimpleFold for every character, which
		// matters on styled rows full of box drawing and status glyphs.
		return m.foldedASCII(text)
	}
	m.rs, m.ats = m.rs[:0], m.ats[:0]
	for i, r := range text {
		m.rs = append(m.rs, r)
		m.ats = append(m.ats, i)
	}
	rs, ats := m.rs, m.ats
	for i := 0; i+len(m.lit) <= len(rs); {
		match := true
		for j, want := range m.lit {
			if !foldEqual(rs[i+j], want) {
				match = false
				break
			}
		}
		if !match {
			i++
			continue
		}
		end := len(text)
		if i+len(m.lit) < len(rs) {
			end = ats[i+len(m.lit)]
		}
		found = append(found, [2]int{ats[i], end})
		i += len(m.lit)
	}
	return found
}

// foldASCII maps each rune in an ASCII letter's simple-folding orbit to its
// lowercase ASCII letter. Runes absent from the table cannot match any ASCII
// query byte.
var foldASCII = func() map[rune]byte {
	m := make(map[rune]byte, 96)
	for b := byte('a'); b <= 'z'; b++ {
		start := rune(b)
		for r := start; ; {
			m[r] = b
			r = unicode.SimpleFold(r)
			if r == start {
				break
			}
		}
	}
	return m
}()

type foldSeq struct {
	enc string
	b   byte
}

// foldLead indexes the UTF-8 encodings of non-ASCII runes that fold to an
// ASCII letter by their leading byte. Only two runes qualify (long s and the
// Kelvin sign), so the common path never decodes UTF-8.
var foldLead = func() [256][]foldSeq {
	var table [256][]foldSeq
	for r, b := range foldASCII {
		if r < utf8.RuneSelf {
			continue
		}
		enc := string(r)
		table[enc[0]] = append(table[enc[0]], foldSeq{enc, b})
	}
	return table
}()

// foldMatchASCII matches an ASCII needle at text[at:] under simple case
// folding and returns the byte offset just past the match.
func foldMatchASCII(text string, at int, needle []byte) (int, bool) {
	i := at
	for _, want := range needle {
		if i >= len(text) {
			return 0, false
		}
		b := text[i]
		if b < utf8.RuneSelf {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != want {
				return 0, false
			}
			i++
			continue
		}
		seqs := foldLead[b]
		if len(seqs) == 0 {
			return 0, false
		}
		matched := false
		for _, seq := range seqs {
			if seq.b == want && len(text)-i >= len(seq.enc) && text[i:i+len(seq.enc)] == seq.enc {
				i += len(seq.enc)
				matched = true
				break
			}
		}
		if !matched {
			return 0, false
		}
	}
	return i, true
}

// foldedASCII scans text for an ASCII needle using simple case folding while
// keeping byte offsets. Matches do not overlap, like the other literal paths.
func (m *findMatcher) foldedASCII(text string) [][2]int {
	var found [][2]int
	needle := m.ascii
	first, n := needle[0], len(text)
	for i := 0; i < n; {
		b := text[i]
		if b < utf8.RuneSelf {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != first {
				i++
				continue
			}
		} else if len(foldLead[b]) == 0 {
			i++
			continue
		}
		if end, ok := foldMatchASCII(text, i, needle); ok {
			found = append(found, [2]int{i, end})
			i = end
			continue
		}
		i++
	}
	return found
}

// spans finds every non-overlapping match in one plain line.
func (m *findMatcher) spans(text string) []findSpan {
	if m == nil || m.query == "" || text == "" {
		return nil
	}
	var offsets [][2]int
	switch {
	case m.re != nil:
		for _, p := range m.re.FindAllStringIndex(text, -1) {
			if p[0] < p[1] {
				offsets = append(offsets, [2]int{p[0], p[1]})
			}
		}
	case m.fold:
		offsets = m.folded(text)
	default:
		offsets = m.literal(text)
	}
	if len(offsets) == 0 {
		return nil
	}
	bounds := findColumns(text)
	spans := make([]findSpan, 0, len(offsets))
	for _, o := range offsets {
		col, end := colStart(bounds, o[0]), colEnd(bounds, o[1])
		if end <= col {
			continue
		}
		spans = append(spans, findSpan{start: o[0], end: o[1], col: col, width: end - col})
	}
	return spans
}

// findScanLines returns every searchable plain row of t: the scrollback
// first, then the screen rows. In the alternate screen only the screen is
// searchable. The row index is the absolute row used by findMatch.
func findScanLines(t *tab) []string {
	if t == nil || t.vt == nil {
		return nil
	}
	var rows []string
	if !t.vt.IsAltScreen() {
		n := t.vt.ScrollbackLen()
		sb := t.vt.Scrollback()
		rows = make([]string, 0, n+1)
		for i := 0; i < n; i++ {
			if line := sb.Line(i); line != nil {
				// Trim like screen rows and painted rows, so a hit on
				// trailing styled blanks is never counted but not drawn.
				rows = append(rows, strings.TrimRight(line.String(), " "))
			} else {
				rows = append(rows, "")
			}
		}
	}
	w, h := t.vt.Width(), t.vt.Height()
	buf := make([]byte, 0, w*4+16)
	for y := 0; y < h; y++ {
		rows = append(rows, scanScreenRow(t.vt, w, y, &buf))
	}
	return rows
}

// findScanScreen returns the current screen rows as searchable plain text.
// Reading cells directly mirrors Render() without building and stripping a
// styled snapshot of the whole screen.
func findScanScreen(t *tab) []string {
	if t == nil || t.vt == nil {
		return nil
	}
	w, h := t.vt.Width(), t.vt.Height()
	rows := make([]string, h)
	buf := make([]byte, 0, w*4+16)
	for y := 0; y < h; y++ {
		rows[y] = scanScreenRow(t.vt, w, y, &buf)
	}
	return rows
}

// scanScreenRow is the plain text of one screen row, matching the old
// ansi.Strip(strings.TrimSuffix(Render line, "\r")) with trailing blanks
// trimmed. uv.Line.String keeps interior empty cells as single spaces while
// wide cells are followed by a zero-width placeholder.
func scanScreenRow(vt *cvt.Emulator, w, y int, buf *[]byte) string {
	b := (*buf)[:0]
	pending := 0
	for x := 0; x < w; x++ {
		c := vt.CellAt(x, y)
		if c == nil || c.IsZero() {
			continue
		}
		if c.Equal(&uv.EmptyCell) {
			pending++
			continue
		}
		for pending > 0 {
			b = append(b, ' ')
			pending--
		}
		b = append(b, c.Content...)
	}
	for len(b) > 0 && b[len(b)-1] == ' ' {
		b = b[:len(b)-1]
	}
	*buf = b
	return string(b)
}

// findBase is the absolute row where screen rows begin: the scrollback
// length, or zero on the alternate screen.
func findBase(t *tab) int {
	if t == nil || t.vt == nil || t.vt.IsAltScreen() {
		return 0
	}
	return t.vt.ScrollbackLen()
}

// findTopRow is the absolute row currently painted at the top of the pane.
func (a *app) findTopRow(t *tab) int {
	if t == nil || t.vt == nil || t.vt.IsAltScreen() {
		return 0
	}
	return max(0, t.vt.ScrollbackLen()-(t.scroll+t.fill))
}

// openFind opens the compact find bar on the active tab. The view stays
// where it is. Nothing is sent to the program inside the tab while it's open.
func (a *app) openFind() {
	t := a.active
	if t == nil || t.vt == nil || t.dormant || a.pasting || a.activePrompt() != nil {
		return
	}
	a.closeOverlays()
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.deselect()
	a.foldDown = nil
	a.side.focus = false
	t.foldView = nil
	t.detailFocus = ""
	if a.subviewActive(t) {
		t.subs.closeView()
	}
	// Keep the live bottom row (often the composer) visible when opening
	// at the edge; otherwise keep the top row being read in place. The
	// alternate screen starts from its top row.
	delta := 0
	if t.scroll == 0 && !t.vt.IsAltScreen() {
		delta = 1
	}
	a.find = &findState{tab: t, current: -1, delta: delta}
	a.findUpdate(a.find, false)
	a.dirty = true
}

// closeFind closes the bar and leaves the scroll position as it is.
func (a *app) closeFind() {
	if a.find == nil {
		return
	}
	a.find = nil
	a.dirty = true
}

func (a *app) findOptAt(p pointer) int {
	f := a.find
	if f == nil || a.paneY(p.y) != 0 {
		return 0
	}
	col := p.x - 1 - a.panelOffset()
	if f.caseTo > f.caseFrom && col >= f.caseFrom && col < f.caseTo {
		return 1
	}
	if f.regexTo > f.regexFrom && col >= f.regexFrom && col < f.regexTo {
		return 2
	}
	return 0
}

func (a *app) findHover(p pointer) {
	f := a.find
	if f == nil {
		return
	}
	opt := a.findOptAt(p)
	if f.hoverOpt != opt {
		f.hoverOpt = opt
		a.dirty = true
	}
}

func (a *app) clearFindHover() {
	if a.find != nil && a.find.hoverOpt != 0 {
		a.find.hoverOpt = 0
		a.dirty = true
	}
}

func (a *app) findMouse(p pointer) bool {
	f := a.find
	if f == nil || p.release || p.code != 0 {
		return false
	}
	switch a.findOptAt(p) {
	case 1:
		f.caseSensitive = !f.caseSensitive
		a.findChanged()
		return true
	case 2:
		f.regex = !f.regex
		a.findChanged()
		return true
	default:
		return false
	}
}

// overlapRows returns the length of the longest suffix of oldRows that is
// a prefix of newRows. It uses KMP so a full 4,096-line ring rescan stays
// linear even when many rows repeat.
func overlapRows(oldRows, newRows []string) int {
	if len(oldRows) == 0 || len(newRows) == 0 {
		return 0
	}
	m := min(len(newRows), len(oldRows))
	pi := make([]int, m)
	for i := 1; i < m; i++ {
		j := pi[i-1]
		for j > 0 && newRows[i] != newRows[j] {
			j = pi[j-1]
		}
		if newRows[i] == newRows[j] {
			j++
		}
		pi[i] = j
	}
	j := 0
	for i := 0; i < len(oldRows); i++ {
		for j > 0 && oldRows[i] != newRows[j] {
			j = pi[j-1]
		}
		if oldRows[i] == newRows[j] {
			j++
		}
		if j == m {
			if i == len(oldRows)-1 {
				return m
			}
			j = pi[j-1]
		}
	}
	return j
}

// scanCache remembers the plain rows of a scan so the next one only reads
// the rows that were appended or rewritten.
type scanCache struct {
	rows    []string
	base    int    // scrollback length at the last scan
	evicted int    // tab.evicted at the last scan
	epoch   uint64 // tab history-clear counter at the last scan
	w, h    int    // terminal size at the last scan
	rows     []string
	base     int    // scrollback length at the last scan
	evicted  int    // tab.evicted at the last scan
	epoch    uint64 // tab history-clear counter at the last scan
	pushes   uint64 // exact scrollback pushes at the last scan
	gen      uint64 // scrollback ring generation (clear/resize) at the last scan
	maxLines int    // scrollback capacity at the last scan
	sb       *cvt.Scrollback
	w, h     int // terminal size at the last scan
}

// rowShift returns how many rows the top of the old scan was dropped by
// a full scrollback ring, so old absolute rows map to row-shift now.
func (c *scanCache) rowShift(rows []string, base int, t *tab) int {
	if len(c.rows) == 0 || t == nil || t.vt == nil || t.vt.IsAltScreen() {
		return 0
	}
	oldBase := c.base
	if oldBase == 0 {
		return 0
	}
	// Trust the exact eviction count only for the same untouched ring.
	if c.sb != nil && c.sb == t.vt.Scrollback() && c.gen == t.hist.gen && c.epoch == t.hist.epoch && c.maxLines == c.sb.MaxLines() {
		if delta := t.evicted - c.evicted; delta > 0 && base >= oldBase {
			return delta
		}
	}
	oldHist := c.rows[:min(oldBase, len(c.rows))]
	newHist := rows[:min(base, len(rows))]
	return max(0, len(oldHist)-overlapRows(oldHist, newHist))
}

// refresh returns the rows findScanLines would produce, reusing the history
// rows of the previous scan that still sit in the scrollback. It updates the
// cache and reports how many old history rows were dropped when that is known.
func (c *scanCache) refresh(t *tab) (rows []string, shift int, known bool) { // known: shift is exact
	t.trackHistory()
	t.syncHistory()
	screen := findScanScreen(t)
	base := findBase(t)
	oldBase := c.base
	oldRows := c.rows
	oldEvicted, oldEpoch, oldW, oldH := c.evicted, c.epoch, c.w, c.h
	oldPushes, oldGen, oldMax, oldSB := c.pushes, c.gen, c.maxLines, c.sb
	n := t.vt.ScrollbackLen()
	sb := t.vt.Scrollback()
	plain := func(i int) string {
		if sb == nil {
			return ""
		}
		if line := sb.Line(i); line != nil {
			return strings.TrimRight(line.String(), " ")
		}
		return ""
	}
	h := &t.hist
	store := func() {
		c.rows, c.base, c.evicted = rows, base, t.evicted
		c.epoch, c.w, c.h = h.epoch, t.vt.Width(), t.vt.Height()
		c.pushes, c.gen, c.maxLines, c.sb = h.pushes, h.gen, 0, nil
		if sb != nil {
			c.maxLines, c.sb = sb.MaxLines(), sb
		}
	}
	if t.vt.IsAltScreen() {
		rows = screen
		store()
		return rows, 0, false
	}
	resized := oldW != 0 && (oldW != t.vt.Width() || oldH != t.vt.Height())
	sameRing := oldSB != nil && oldSB == sb
	if oldBase > 0 && len(oldRows) >= oldBase && !resized && oldEpoch == h.epoch {
		oldHist := oldRows[:oldBase]
		// verify checks every row, so repeated text can never hide a
		// rewritten or shifted history from the cache.
		verify := func(k int) bool {
			plen := oldBase - k
			if k < 0 || plen < 0 || plen > n || plen > len(oldHist) {
				return false
			}
			for j := 0; j < plen; j++ {
				if plain(j) != oldHist[k+j] {
					return false
				}
			}
			return true
		}
		k, ok := -1, false
		if sameRing && oldGen == h.gen && oldMax == sb.MaxLines() && base >= oldBase {
			// The ring only changes through the push tap between scans on
			// this tab, so pushes and evictions give the exact shift.
			pushed := int(h.pushes - oldPushes)
			evicted := t.evicted - oldEvicted
			// Every push and eviction went through the tap on this ring and
			// no clear/resize happened since, so this shift is exact.
			if pushed >= 0 && evicted >= 0 && evicted <= oldBase && oldBase-evicted+pushed == n {
				k, ok = evicted, true
			}
		}
		if !ok && verify(0) {
			k, ok = 0, true
		}
		if !ok {
			if evicted := t.evicted - oldEvicted; evicted >= 0 && evicted <= oldBase && verify(evicted) {
				k, ok = evicted, true
			}
		}
		if !ok {
			// Writes straight to the emulator bypass the tap. Find where
			// the old tail landed near the end, then verify every row.
			last := oldHist[oldBase-1]
			for i := n - 1; i >= 0 && n-1-i <= 256; i-- {
				if plain(i) != last {
					continue
				}
				if k = oldBase - 1 - i; k >= 0 && verify(k) {
					ok = true
					break
				}
			}
		}
		if ok {
			plen := oldBase - k
			rows = make([]string, 0, n+len(screen))
			rows = append(rows, oldHist[k:]...)
			for i := plen; i < n; i++ {
				rows = append(rows, plain(i))
			}
			rows = append(rows, screen...)
			store()
			return rows, k, true
		}
	}
	rows = make([]string, 0, n+len(screen))
	for i := 0; i < n; i++ {
		rows = append(rows, plain(i))
	}
	rows = append(rows, screen...)
	store()
	return rows, 0, false
}

// findUpdate rebuilds the matcher and matches from the tab's current rows.
// With pick, the next match at or after the previous current match (or the
// top of the pane) becomes current. Without pick, the same occurrence stays
// focused even when a full scrollback ring dropped rows, and if that row
// itself was dropped, focus moves to the nearest match after it. It never
// scrolls.
func (a *app) findUpdate(f *findState, pick bool) {
	if f == nil || f.tab == nil || f.tab.vt == nil {
		return
	}
	// Output and resize mark the search stale. Typing or toggling options
	// without new output keeps the same rows, so skip rendering the screen
	// again for every keystroke.
	rescan := f.stale || len(f.cache.rows) == 0
	f.stale = false
	old := f.cache
	var oldMatches []findMatch
	if rescan {
		oldMatches = f.matches
	}
	var rows []string
	var shift int
	shiftKnown := true
	if rescan {
		rows, shift, shiftKnown = f.cache.refresh(f.tab)
		if !shiftKnown {
			shift = old.rowShift(rows, f.cache.base, f.tab)
		}
	} else {
		rows = f.cache.rows
	}
	sameMatcher := f.matcherReady && f.matcherCase == f.caseSensitive && f.matcherRegex == f.regex &&
		f.matcher != nil && f.matcher.query == f.query
	previous := f.current
	prev := findMatch{}
	hasPrev := previous >= 0 && previous < len(f.matches)
	if hasPrev {
		prev = f.matches[previous]
	}
	anchorRow, anchorStart, hasAnchor := 0, 0, false
	if pick {
		if hasPrev {
			anchorRow, anchorStart, hasAnchor = prev.row-shift, prev.start, true
			if prev.row < shift {
				// The focused row was evicted; the nearest match after it
				// is now the first surviving one.
				anchorRow, anchorStart = 0, 0
			}
		} else {
			anchorRow, anchorStart, hasAnchor = a.findTopRow(f.tab), 0, true
		}
	}
	m := f.matcher
	var err error
	if !sameMatcher {
		m, err = newFindMatcher(f.query, f.caseSensitive, f.regex)
		f.matcher = m
		f.matcherReady = true
		f.matcherCase, f.matcherRegex = f.caseSensitive, f.regex
	}
	f.err = ""
	// Keep card focus on the card owning the focused match (or clear it when
	// the match sits in ordinary conversation text).
	defer a.syncFindCard(f)
	if err != nil {
		f.err = local("正则无效", "invalid regex")
		f.matches = nil
		f.current = -1
		return
	}
	if f.query == "" {
		f.matches = nil
		f.current = -1
		return
	}
	var matches []findMatch
	switch {
	case !rescan && sameMatcher:
		// The cached rows did not change; the existing matches still hold.
		matches = f.matches
	case rescan && sameMatcher && shiftKnown:
		// Shift the surviving old matches in place and only scan rows that
		// are new since the previous scan. Evicted and old-screen matches
		// drop out here.
		matches = oldMatches[:0]
		oldBase := old.base
		for _, mm := range oldMatches {
			if mm.row >= shift && mm.row < oldBase {
				mm.row -= shift
				matches = append(matches, mm)
			}
		}
		// History rows at oldBase-shift and beyond are new rows (or were
		// screen rows before), so scan them fresh.
		for row := max(0, oldBase-shift); row < len(rows); row++ {
			for _, sp := range m.spans(rows[row]) {
				matches = append(matches, findMatch{row: row, start: sp.start, end: sp.end, col: sp.col, width: sp.width})
			}
		}
	default:
		matches = make([]findMatch, 0, len(f.matches))
		for row, text := range rows {
			for _, sp := range m.spans(text) {
				matches = append(matches, findMatch{row: row, start: sp.start, end: sp.end, col: sp.col, width: sp.width})
			}
		}
	}
	f.matches = matches
	if len(matches) == 0 {
		f.current = -1
		return
	}
	if pick && hasAnchor {
		f.current = len(matches)
		for i, m := range matches {
			if m.row > anchorRow || m.row == anchorRow && m.start >= anchorStart {
				f.current = i
				break
			}
		}
		if f.current == len(matches) {
			f.current = 0
		}
		return
	}
	if hasPrev {
		// Replacing a block in the middle of history defeats suffix/prefix
		// overlap. A still-present card is a stronger anchor than row shift.
		if ref := f.tab.cardFocus; ref != "" {
			anchor := prev.row - shift
			best, distance := -1, len(rows)+len(old.rows)+max(prev.row, shift)
			for i, m := range matches {
				d := max(m.row-anchor, anchor-m.row)
				if d > distance || (d == distance && m.start != prev.start) {
					continue
				}
				if findCardRef(rows, m.row) == ref {
					best, distance = i, d
					if d == 0 && m.start == prev.start {
						break
					}
				}
			}
			if best >= 0 {
				f.current = best
				return
			}
		}
		if prev.row < shift {
			// The focused row itself was evicted: move to the nearest match
			// after it, without moving the view.
			f.current = 0
			return
		}
		row, start := prev.row-shift, prev.start
		f.current = len(matches)
		for i, m := range matches {
			if m.row > row || m.row == row && m.start >= start {
				f.current = i
				break
			}
		}
		if f.current == len(matches) {
			f.current = 0
		}
		return
	}
	if previous < 0 {
		f.current = 0
	} else {
		f.current = min(previous, len(matches)-1)
	}
}

// findChanged rescans after the query or an option changed, selects the
// closest match from the current position and reveals it.
func (a *app) findChanged() {
	f := a.find
	if f == nil {
		return
	}
	a.findUpdate(f, true)
	a.findReveal()
	a.dirty = true
}

// findStep moves to the next or previous match, wrapping around.
func (a *app) findStep(dir int) {
	f := a.find
	if f == nil {
		return
	}
	stale := f.stale
	wasNone := f.current < 0 || f.current >= len(f.matches)
	if stale {
		a.findUpdate(f, false)
	}
	if f.err != "" || len(f.matches) == 0 {
		return
	}
	if stale && wasNone && f.current >= 0 && f.current < len(f.matches) {
		// A stale 0/0 scan just found its first match: show it instead of
		// stepping past it.
		a.syncFindCard(f)
		a.findReveal()
		a.dirty = true
		return
	}
	if f.current < 0 || f.current >= len(f.matches) {
		f.current = 0
	} else {
		n := len(f.matches)
		f.current = ((f.current+dir)%n + n) % n
	}
	a.syncFindCard(f)
	a.findReveal()
	a.dirty = true
}

// findCardRef resolves the foldable card a search hit row belongs to. A
// heading row is its own card; a detail rail or footer belongs to the card
// that opens it; rows indented directly under a card heading belong to that
// card. Ordinary conversation rows return "".
func findCardRef(rows []string, row int) string {
	if row < 0 || row >= len(rows) {
		return ""
	}
	line := rows[row]
	if ref := foldHeading(line); ref != "" {
		return ref
	}
	if m := detailFooter.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if onRail(line) {
		// The footer below names the detail's card exactly.
		for j := row; j < len(rows) && j <= row+detailRows+1; j++ {
			if m := detailFooter.FindStringSubmatch(rows[j]); m != nil {
				return m[1]
			}
			if j > row && !onRail(rows[j]) {
				break
			}
		}
		// The heading may be above a footer that fell out of the scan.
		for j := row; j >= 0 && j >= row-detailRows && onRail(rows[j]); j-- {
			if j > 0 {
				if ref := foldHeading(rows[j-1]); ref != "" {
					return ref
				}
			}
		}
		return ""
	}
	// Indentation alone is ambiguous: a reply can also start two cells in.
	// Require a preview marker before accepting its wrapped continuations.
	for j := row; j > 0 && j >= row-detailRows; j-- {
		s := strings.TrimSpace(rows[j])
		if strings.HasPrefix(s, "⎿") || strings.HasPrefix(s, "├") || strings.HasPrefix(s, "└") {
			return foldHeading(rows[j-1])
		}
		if s == "" || indent(rows[j]) < 4 || detailFooter.MatchString(rows[j]) {
			break
		}
	}
	return ""
}

// syncFindCard points card focus at the card owning the focused match.
func (a *app) syncFindCard(f *findState) {
	if f == nil || f.tab == nil || f.tab != a.active || a.find != f {
		return
	}
	ref := ""
	if f.current >= 0 && f.current < len(f.matches) {
		ref = findCardRef(f.cache.rows, f.matches[f.current].row)
	}
	a.setCardFocus(f.tab, ref)
}

// findToggleCard folds or unfolds the card under the focused match while the
// search bar stays open, then rescans so match indices follow the new rows
// without scrolling the reading position.
func (a *app) findToggleCard(f *findState) {
	if f == nil || f.tab == nil || f.tab != a.active || f.tab.cardFocus == "" || f.tab.vt == nil || f.tab.vt.IsAltScreen() {
		return
	}
	t := f.tab
	a.sendFold(t, t.cardFocus)
	a.findUpdate(f, false)
	a.dirty = true
}

// findReveal scrolls the active tab so the current match sits in a clear
// part of the pane, below the bar drawn on its first row.
func (a *app) findReveal() {
	f := a.find
	if f == nil || f.tab == nil || f.tab.vt == nil || f.tab != a.active {
		return
	}
	if f.current < 0 || f.current >= len(f.matches) {
		return
	}
	t := f.tab
	m := f.matches[f.current]
	if t.vt.IsAltScreen() {
		t.foldView = nil
		t.detailFocus = ""
		// The alternate screen has no scroll offset. Choose which edge
		// row the bar hides so the focused match stays visible.
		if a.h > 1 {
			f.delta = 0
			if m.row >= a.h-1 {
				f.delta = 1
			}
		}
		a.dirty = true
		return
	}
	a.findScrollTo(t, m)
}

func (a *app) findScrollTo(t *tab, m findMatch) {
	t.cancelReadingReplay()
	n := t.vt.ScrollbackLen()
	fill := max(0, min(t.fill, n))
	maxScroll := max(0, n-fill)
	screen := m.row >= n
	display := m.row
	if screen {
		display = t.dock.visibleY(m.row - n)
		if display < 0 {
			return
		}
	}
	// Slot 0 is the search bar itself; rows 1..h-1 show a window of the
	// pane that is one row shorter, dropping its top or bottom row.
	target := min(max(1, a.h/3), max(0, a.h-1))
	if a.h <= 1 {
		target = 0
	}
	base := m.row - n + fill // full-pane row of the match before scrolling
	if screen {
		base = display + fill
	}
	scroll := max(0, min(maxScroll, target-base))
	full := base + scroll
	delta := 0
	if a.h > 1 && full >= a.h-1 {
		delta = 1 // the bottom pane row is only reachable as slot h-1
	}
	if f := a.find; f != nil {
		f.delta = delta
	}
	t.foldView = nil
	t.detailFocus = ""
	t.scrollEsc = time.Time{}
	t.rebuild = nil
	t.scroll = scroll
	if t.scroll > 0 {
		t.watchHistory()
	} else {
		t.bottom()
	}
	a.dirty = true
}

// findTyped extracts printable text from a press. Escape sequences and
// control characters are never text here.
func findTyped(seq []byte) (string, bool) {
	if len(seq) == 0 || seq[0] == 27 || !utf8.Valid(seq) {
		return "", false
	}
	var b strings.Builder
	for _, r := range string(seq) {
		if r == utf8.RuneError || r < 32 || r == 127 || unicode.IsControl(r) {
			return "", false
		}
		if !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return "", false
		}
		b.WriteRune(r)
	}
	return b.String(), b.Len() > 0
}

// findKey handles one key while the find bar is open. It consumes every
// key, so nothing typed while searching reaches the program in the tab.
func (a *app) findKey(k press) bool {
	f := a.find
	if f == nil {
		return false
	}
	seq := k.seq
	if len(seq) == 0 {
		return true
	}
	if c, ok := readChord(seq); ok && !a.pasting {
		switch {
		case c == chord{keyEsc, 0}:
			a.closeFind()
			return true
		case c == (chord{'o', ctrlMod}):
			// Toggle just the card under the focused match; the bar owns Ctrl+O.
			a.findToggleCard(f)
			return true
		case c.key == keyEnter && c.mods == 0, c.key == keyF1-2 && c.mods == 0:
			a.findStep(1)
			return true
		case c.key == keyEnter && c.mods == shiftMod, c.key == keyF1-2 && c.mods == shiftMod:
			a.findStep(-1)
			return true
		case c == chord{'c', altMod}:
			f.caseSensitive = !f.caseSensitive
			a.findChanged()
			return true
		case c == chord{'r', altMod}:
			f.regex = !f.regex
			a.findChanged()
			return true
		case c.key == keyBackspace && c.mods&^ctrlMod == 0:
			if c.mods&ctrlMod != 0 {
				if f.query != "" {
					f.query = ""
					a.findChanged()
				}
				return true
			}
			if runes := []rune(f.query); len(runes) > 0 {
				f.query = string(runes[:len(runes)-1])
				a.findChanged()
			}
			return true
		case c == chord{'u', ctrlMod}:
			if f.query != "" {
				f.query = ""
				a.findChanged()
			}
			return true
		}
		if action, bound := a.shortcuts().actions[c]; bound {
			switch action {
			case globalDetails:
				if f.tab == a.active && f.tab.vt != nil && !f.tab.vt.IsAltScreen() {
					a.nativeDetails(f.tab, k, true)
				}
				return true
			case findAction:
				a.closeFind()
				return true
			case prevCard:
				a.findStep(-1)
				return true
			case nextCard:
				a.findStep(1)
				return true
			}
		}
	}
	if text, ok := findTyped(seq); ok {
		f.query += text
		a.findChanged()
	}
	return true
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Subsession is an in-tab layer owned by the launcher, not another top-bar
// tab. The extension keeps the snapshot current; the launcher only renders it
// and sends small private command files back through the tab channel.
var (
	subGreen  = "\x1b[38;2;131;205;162m"
	subAmber  = "\x1b[38;2;240;187;107m"
	subRed    = "\x1b[38;2;242;133;128m"
	subDim    = "\x1b[38;2;93;104;119m"
	subBright = "\x1b[38;2;215;225;237m"
)

const (
	subBold    = "\x1b[1m"
	subBoldOff = "\x1b[22m"
)

type subNotice struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type subOption struct {
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

type subPrompt struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Title       string      `json:"title"`
	Detail      string      `json:"detail"`
	Placeholder string      `json:"placeholder"`
	Secret      bool        `json:"secret"`
	Initial     int         `json:"initial"`
	Options     []subOption `json:"options"`
}

type subToolRow struct {
	Label  string   `json:"label"`
	Target string   `json:"target"`
	State  string   `json:"state"`
	Since  int64    `json:"since"`
	Lines  []string `json:"lines"`
}

type subBlock struct {
	K      string       `json:"k"`
	From   string       `json:"from"`
	Text   string       `json:"text"`
	State  string       `json:"state"`
	Tone   string       `json:"tone"`
	Report bool         `json:"report"`
	Rows   []subToolRow `json:"rows"`
}

type subInfo struct {
	Ref          int        `json:"ref"`
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
	Model        string     `json:"model"`
	ModelKey     string     `json:"modelKey"`
	Effort       string     `json:"effort"`
	Effective    string     `json:"effective"`
	Activity     string     `json:"activity"`
	CreatedAt    int64      `json:"createdAt"`
	StartedAt    int64      `json:"startedAt"`
	EndedAt      int64      `json:"endedAt"`
	ActiveSince  int64      `json:"activeSince"`
	ContextCount int        `json:"contextCount"`
	Report       string     `json:"report"`
	Error        string     `json:"error"`
	SessionID    string     `json:"sessionId"`
	SessionFile  string     `json:"sessionFile"`
	Prompt       *subPrompt `json:"prompt"`
	Blocks       []subBlock `json:"blocks"`
	Stream       string     `json:"stream"`
}

type subSnapshot struct {
	V       int        `json:"v"`
	Session string     `json:"session"`
	Owner   string     `json:"owner"`
	Updated int64      `json:"updated"`
	Subs    []subInfo  `json:"subs"`
	Notice  *subNotice `json:"notice"`
}

const (
	subHitBack   = "back"
	subHitStop   = "stop"
	subHitPrev   = "prev"
	subHitNext   = "next"
	subHitGroup  = "group"
	subHitOption = "option"
)

type subHit struct {
	row, from, to int
	kind          string
	sub           string
	index         int
}

type subsState struct {
	raw            string
	rawData        []byte
	subsMod        time.Time
	subsSize       int64
	subsTracked    bool
	noticeAt       int64
	data           subSnapshot
	view           string
	top            int
	follow         bool
	expanded       map[string]bool
	drafts         map[string]string
	visibleRequest string
	promptID       string
	promptInput    string
	promptChoice   int
	hits           []subHit
	bodyRows       int
	bodyCount      int
	lastPaint      time.Time
	cursorRow      int
	cursorCol      int
	cursorValid    bool
}

var subMarker = regexp.MustCompile(`#s([1-9][0-9]{0,8}) [▸▾]\s*$`)

func (s *subsState) open(id string) {
	s.view = id
	s.top = 0
	s.follow = true
	s.visibleRequest = ""
	s.promptID = ""
	s.promptInput = ""
	s.promptChoice = 0
	s.hits = nil
	s.cursorValid = false
}
func (s *subsState) closeView() {
	if s.view == "" {
		return
	}
	s.view = ""
	s.top = 0
	s.follow = false
	s.hits = nil
	s.cursorValid = false
}
func subByID(snap subSnapshot, id string) *subInfo {
	for i := range snap.Subs {
		if snap.Subs[i].ID == id {
			return &snap.Subs[i]
		}
	}
	return nil
}
func subByRef(snap subSnapshot, ref int) *subInfo {
	for i := range snap.Subs {
		if snap.Subs[i].Ref == ref {
			return &snap.Subs[i]
		}
	}
	return nil
}

// sanitizeSubText strips terminal control characters and invisible format
// characters from untrusted snapshot text. Newlines are kept so multi-line
// reports, prompts and blocks stay structured.
func sanitizeSubText(s string) string {
	if s == "" {
		return s
	}
	if strings.IndexByte(s, 0x1b) >= 0 || strings.IndexByte(s, 0x9b) >= 0 {
		s = ansi.Strip(s)
	}
	needs := false
	for _, r := range s {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
}

// sanitizeSubSnapshot scrubs every display field of a snapshot before it can
// reach terminal rows. The raw snapshot text is kept separately for change
// detection.
func sanitizeSubSnapshot(snap *subSnapshot) {
	for i := range snap.Subs {
		sub := &snap.Subs[i]
		sub.Name = sanitizeSubText(sub.Name)
		sub.Activity = sanitizeSubText(sub.Activity)
		sub.Report = sanitizeSubText(sub.Report)
		sub.Error = sanitizeSubText(sub.Error)
		sub.Stream = sanitizeSubText(sub.Stream)
		sub.Model = sanitizeSubText(sub.Model)
		sub.Effort = sanitizeSubText(sub.Effort)
		sub.Effective = sanitizeSubText(sub.Effective)
		if p := sub.Prompt; p != nil {
			p.Title = sanitizeSubText(p.Title)
			p.Detail = sanitizeSubText(p.Detail)
			p.Placeholder = sanitizeSubText(p.Placeholder)
			for j := range p.Options {
				p.Options[j].Label = sanitizeSubText(p.Options[j].Label)
				p.Options[j].Detail = sanitizeSubText(p.Options[j].Detail)
			}
		}
		for j := range sub.Blocks {
			b := &sub.Blocks[j]
			b.From = sanitizeSubText(b.From)
			b.Text = sanitizeSubText(b.Text)
			b.State = sanitizeSubText(b.State)
			b.Tone = sanitizeSubText(b.Tone)
			for k := range b.Rows {
				row := &b.Rows[k]
				row.Label = sanitizeSubText(row.Label)
				row.Target = sanitizeSubText(row.Target)
				row.State = sanitizeSubText(row.State)
				for l := range row.Lines {
					row.Lines[l] = sanitizeSubText(row.Lines[l])
				}
			}
		}
	}
	if snap.Notice != nil {
		snap.Notice.Text = sanitizeSubText(snap.Notice.Text)
	}
}

// pollSubsessions reads the latest snapshot the extension published. Unlike
// single-shot control files, .subs stays in place and is replaced atomically.
func (a *app) pollSubsessions() {
	for _, t := range a.tabs {
		if t == nil || t.channel == "" {
			continue
		}
		path := t.channel + ".subs"
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		// Unchanged snapshots are skipped by stat alone; the short freshness
		// guard keeps back-to-back rewrites on coarse timestamps visible.
		if t.subs.subsTracked && t.subs.data.Session == t.id &&
			st.Size() == t.subs.subsSize && st.ModTime().Equal(t.subs.subsMod) &&
			time.Since(t.subs.subsMod) > 50*time.Millisecond {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if t.subs.data.Session == t.id && bytes.Equal(b, t.subs.rawData) {
			t.subs.subsTracked = true
			t.subs.subsSize = st.Size()
			t.subs.subsMod = st.ModTime()
			continue
		}
		var snap subSnapshot
		if json.Unmarshal(b, &snap) != nil || snap.V != 1 {
			continue
		}
		sanitizeSubSnapshot(&snap)
		raw := string(b)
		// The short names (s1, s2, ...) are local to a single conversation.
		// Do not carry drafts, focus or approvals across a switch or rewind.
		if snap.Session != t.id || snap.Session != t.subs.data.Session || snap.Owner != t.subs.data.Owner {
			t.subs = subsState{}
			if t == a.active {
				a.dirty = true
			}
			if snap.Session != t.id {
				continue
			}
		}
		if a.switcher != nil {
			a.dirty = true
		}
		if a.side.open {
			a.barDirty = true
		}
		wasWorking, wasWaiting := tabSubsState(t)
		t.subs.raw = raw
		t.subs.rawData = b
		t.subs.subsMod = st.ModTime()
		t.subs.subsSize = st.Size()
		t.subs.subsTracked = true
		t.subs.data = snap
		if nowWorking, nowWaiting := tabSubsState(t); nowWorking != wasWorking || nowWaiting != wasWaiting {
			a.barDirty = true
			if nowWaiting && !wasWaiting {
				a.touchAttention(t)
			}
		}
		if snap.Notice != nil && snap.Notice.At != t.subs.noticeAt {
			t.subs.noticeAt = snap.Notice.At
			if t == a.active && snap.Notice.Text != "" {
				a.alert(snap.Notice.Text)
			}
		}
		if t.subs.view != "" {
			sub := subByID(snap, t.subs.view)
			if sub == nil {
				t.subs.closeView()
			} else if sub.Prompt == nil {
				t.subs.promptID = ""
				t.subs.promptInput = ""
			}
		}
		if t == a.active {
			a.dirty = true
		}
	}
	a.settlePendingSub()
}

func (a *app) settlePendingSub() {
	p := a.pendingSub
	if p == nil {
		return
	}
	if time.Now().After(p.until) {
		a.pendingSub = nil
		return
	}
	t := p.tab
	if t == nil || t != a.active || t.subs.data.Session != t.id || t.subs.data.Owner == "" {
		return
	}
	if t.id != p.ownerID {
		a.pendingSub = nil
		return
	}
	if sub := managedChild(t, p.sessionID); sub != nil {
		a.pendingSub = nil
		a.openSub(t, sub.ID)
		return
	}
	// The parent snapshot loaded without this child: resume it as a saved
	// session instead of leaving the click unanswered.
	a.pendingSub = nil
	if err := a.openTab(p.sessionID); err != nil {
		a.alert(err.Error())
	}
}

func (a *app) subviewActive(t *tab) bool {
	return t != nil && t.subs.view != "" && subByID(t.subs.data, t.subs.view) != nil
}

func (a *app) openSub(t *tab, id string) {
	if t == nil || t.asking || subByID(t.subs.data, id) == nil {
		return
	}
	a.deselect()
	a.foldDown = nil
	a.side.focus = false
	t.detailFocus = ""
	a.closeFind()
	a.closeSettings()
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	t.subs.open(id)
	a.dirty = true
	a.barDirty = true
}

func (a *app) subSibling(t *tab, dir int) {
	if t == nil || t.subs.view == "" {
		return
	}
	subs := t.subs.data.Subs
	if len(subs) == 0 {
		return
	}
	idx := 0
	for i := range subs {
		if subs[i].ID == t.subs.view {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(subs)) % len(subs)
	t.subs.open(subs[idx].ID)
	a.dirty = true
	a.barDirty = true
}

func (a *app) subCommand(t *tab, payload map[string]any) {
	if t == nil || t.channel == "" {
		return
	}
	if t.subs.data.Session != t.id || t.subs.data.Owner == "" {
		a.alert(local("子会话已切换", "Subsession changed"))
		return
	}
	payload["owner"] = t.subs.data.Owner
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	a.subSerial++
	path := fmt.Sprintf("%s.subcmd.%d", t.channel, a.subSerial)
	if err := writeControl(path, b); err != nil {
		a.alert(local("无法向子会话发送操作：", "Could not reach the subsession: ") + err.Error())
	}
}

// --- text helpers ------------------------------------------------------------

func subWrap(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\t", "    ")
	text = sanitizeSubText(text)
	var out []string
	for _, paragraph := range strings.Split(text, "\n") {
		var row strings.Builder
		used := 0
		for _, r := range paragraph {
			if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
				continue
			}
			w := ansi.StringWidth(string(r))
			if used+w > width && used > 0 {
				out = append(out, strings.TrimRight(row.String(), " "))
				row.Reset()
				used = 0
			}
			row.WriteRune(r)
			used += w
		}
		out = append(out, strings.TrimRight(row.String(), " "))
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

func fmtSubDur(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

func subStateText(sub *subInfo, now time.Time, en bool) string {
	elapsed := func(start, end int64) string {
		if end == 0 {
			end = now.UnixMilli()
		}
		return fmtSubDur(end - start)
	}
	active := func() int64 {
		if sub.ActiveSince != 0 {
			return sub.ActiveSince
		}
		return sub.StartedAt
	}
	names := map[string][2]string{
		"running": {"运行中", "running"}, "waiting": {"等待批准", "waiting"},
		"completed": {"已完成", "completed"}, "failed": {"已失败", "failed"}, "cancelled": {"已取消", "cancelled"},
	}
	pair := names[sub.State]
	word := pair[0]
	if en {
		word = pair[1]
	}
	start, end := sub.StartedAt, sub.EndedAt
	if sub.State == "running" || sub.State == "waiting" {
		start, end = active(), 0
	}
	return word + " · " + elapsed(start, end)
}

func subMotionMode(motion string) string {
	switch strings.ToLower(strings.TrimSpace(motion)) {
	case "off":
		return "off"
	case "full":
		return "full"
	default:
		return "subtle"
	}
}

func subBreath(now time.Time) float64 {
	return 0.5 + 0.5*math.Sin(float64(now.UnixMilli())/1000.0*4.2)
}

func subMixRGB(r1, g1, b1, r2, g2, b2 int, share float64) string {
	if share < 0 {
		share = 0
	} else if share > 1 {
		share = 1
	}
	r := int(math.Round(float64(r1) + float64(r2-r1)*share))
	g := int(math.Round(float64(g1) + float64(g2-g1)*share))
	b := int(math.Round(float64(b1) + float64(b2-b1)*share))
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func subDotColorAt(state, motion string, now time.Time) string {
	if subMotionMode(motion) == "off" {
		return subDotColor(state)
	}
	switch state {
	case "running":
		return subMixRGB(75, 100, 130, 140, 193, 254, subBreath(now))
	case "waiting":
		return subMixRGB(158, 116, 56, 255, 193, 108, subBreath(now))
	default:
		return subDotColor(state)
	}
}

func subShimmer(text string, now time.Time, r1, g1, b1, r2, g2, b2 int) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	at := math.Mod((float64(now.UnixMilli())/1000.0)*18.0, float64(len(runes)+16))
	var b strings.Builder
	for i, r := range runes {
		d := math.Abs(float64(i+8) - at)
		share := 0.0
		if d < 6 {
			share = 0.5 * (1 + math.Cos(math.Pi*d/6))
		}
		b.WriteString(subMixRGB(r1, g1, b1, r2, g2, b2, share))
		b.WriteRune(r)
	}
	b.WriteString(reset)
	return b.String()
}

func subTail(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	s = sanitizeSubText(s)
	if ansi.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		return "…"
	}
	budget := maxWidth - 1
	runes := []rune(s)
	used := 0
	start := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		w := ansi.StringWidth(string(runes[i]))
		if used+w > budget {
			break
		}
		used += w
		start = i
	}
	return "…" + string(runes[start:])
}

func subDotColor(state string) string {
	switch state {
	case "running":
		return accent
	case "waiting":
		return subAmber
	case "completed":
		return subGreen
	case "failed":
		return subRed
	default:
		return subDim
	}
}
func subDotGlyph(state string) string {
	switch state {
	case "waiting":
		return "!"
	case "running", "completed", "failed":
		return "●"
	default:
		return "○"
	}
}
func subEffortText(sub *subInfo) string {
	if sub.Effort == "" {
		return "auto"
	}
	if sub.Effort == "auto" && sub.Effective != "" {
		return "auto → " + sub.Effective
	}
	return sub.Effort
}
func subShortModel(model string) string {
	m := strings.TrimSpace(model)
	if len(m) > 7 && strings.EqualFold(m[:7], "claude ") {
		return m[7:]
	}
	return m
}
func subFirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}
func subInputText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteRune(' ')
		} else if !unicode.IsControl(r) && !unicode.In(r, unicode.Cf) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// --- line composition --------------------------------------------------------

type subSeg struct {
	raw, plain string
	hit        *subHit
}
type subLine struct {
	raw, plain string
	hits       []subHit
	hasCursor  bool
	cursorCol  int
}

func subPlainSeg(plain, style string) subSeg {
	return subSeg{raw: style + plain + reset, plain: plain}
}
func subClickSeg(plain, style, kind, sub string, index int) subSeg {
	hit := &subHit{kind: kind, sub: sub, index: index}
	return subSeg{raw: style + plain + reset, plain: plain, hit: hit}
}

// subSegs lays clickable segments left to right. A segment that does not fit
// is clipped or skipped; hits cover only what is actually visible.
func subSegs(segs []subSeg, width int) subLine {
	var raw, plain strings.Builder
	var hits []subHit
	x := 0
	for _, seg := range segs {
		if width > 0 && x >= width {
			break
		}
		w := ansi.StringWidth(seg.plain)
		showRaw, showPlain := seg.raw, seg.plain
		sw := w
		if width > 0 && x+w > width {
			sw = width - x
			if sw < 1 {
				break
			}
			showRaw = cut(seg.raw, sw)
			showPlain = ansi.Strip(showRaw)
			w = ansi.StringWidth(showPlain)
		}
		if seg.hit != nil && w > 0 {
			h := *seg.hit
			h.from, h.to = x, x+w-1
			hits = append(hits, h)
		}
		raw.WriteString(showRaw)
		plain.WriteString(showPlain)
		x += w
	}
	return subLine{raw: raw.String(), plain: plain.String(), hits: hits}
}

// subBetween puts left and right segments on one row, truncating the one
// flexible left segment (flex >= 0) before dropping right-hand details.
func subBetween(left, right []subSeg, flex, width int) subLine {
	measure := func(segs []subSeg) int {
		n := 0
		for _, s := range segs {
			n += ansi.StringWidth(s.plain)
		}
		return n
	}
	lw, rw := measure(left), measure(right)
	if flex >= 0 && flex < len(left) && lw+rw+2 > width {
		over := lw + rw + 2 - width
		seg := &left[flex]
		keep := ansi.StringWidth(seg.plain) - over
		if keep < 1 {
			keep = 1
		}
		seg.raw = cut(seg.raw, keep)
		seg.plain = ansi.Strip(seg.raw)
		lw = measure(left)
	}
	gap := width - lw - rw
	if gap < 1 {
		// Drop right segments from the end until they fit, keeping the first
		// and never sacrificing the Stop button.
		for len(right) > 1 && lw+measure(right)+1 > width {
			drop := len(right) - 1
			for drop > 0 && right[drop].hit != nil && right[drop].hit.kind == subHitStop {
				drop--
			}
			right = slices.Delete(right, drop, drop+1)
		}
		gap = max(0, width-lw-measure(right))
		if gap == 0 && lw > 0 && lw+measure(right) > width {
			// Last resort: omit the flexible segment, otherwise keep the left
			// line and drop the right side. subSegs clips whatever remains.
			if flex >= 0 && flex < len(left) {
				trial := append(append([]subSeg{}, left[:flex]...), left[flex+1:]...)
				if measure(trial)+measure(right) <= width {
					left = trial
					lw = measure(left)
				} else {
					right = right[:0]
				}
			} else {
				right = right[:0]
			}
		}
	}
	segs := append([]subSeg{}, left...)
	if gap > 0 {
		segs = append(segs, subPlainSeg(strings.Repeat(" ", gap), ""))
	}
	segs = append(segs, right...)
	return subSegs(segs, width)
}

// --- body rendering ----------------------------------------------------------

func subGroupOpen(st *subsState, sub *subInfo, bi int) bool {
	key := fmt.Sprintf("%s:%d", sub.ID, bi)
	if v, ok := st.expanded[key]; ok {
		return v
	}
	for i := len(sub.Blocks) - 1; i >= 0; i-- {
		if sub.Blocks[i].K == "group" {
			return i == bi
		}
	}
	return false
}

func subGroupSummary(rows []subToolRow, en bool) string {
	type item struct {
		label string
		n     int
	}
	var order []item
	for _, row := range rows {
		label := row.Label
		if label == "" {
			label = "tool"
		}
		found := false
		for i := range order {
			if order[i].label == label {
				order[i].n++
				found = true
				break
			}
		}
		if !found {
			order = append(order, item{label, 1})
		}
	}
	units := map[string][2]string{
		"读取": {"个文件", "files"}, "Read": {"files", "files"},
		"搜索": {"次", "searches"}, "Search": {"searches", "searches"},
		"运行": {"条命令", "commands"}, "Run": {"commands", "commands"},
		"运行测试": {"条命令", "commands"},
		"写入":   {"个文件", "files"}, "Write": {"files", "files"},
		"编辑": {"处", "edits"}, "Edit": {"edits", "edits"},
	}
	var parts []string
	for _, it := range order {
		unit := [2]string{"项操作", "actions"}
		if u, ok := units[it.label]; ok {
			unit = u
		}
		if en {
			parts = append(parts, fmt.Sprintf("%s %d %s", it.label, it.n, unit[1]))
		} else {
			parts = append(parts, fmt.Sprintf("%s %d %s", it.label, it.n, unit[0]))
		}
	}
	sep := "，"
	if en {
		sep = ", "
	}
	return strings.Join(parts, sep)
}

func subBlockLines(st *subsState, sub *subInfo, w int, en bool, now time.Time, motion string) []subLine {
	motion = subMotionMode(motion)
	var out []subLine
	name := sub.Name
	if name == "" {
		name = sub.ID
	}
	tr := func(zh, enText string) string {
		if en {
			return enText
		}
		return zh
	}
	addWrapped := func(firstRaw, firstPlain, contRaw, contPlain, text string) {
		prefixW := ansi.StringWidth(firstPlain)
		lines := subWrap(text, max(4, w-prefixW))
		for i, line := range lines {
			if i == 0 {
				out = append(out, subLine{raw: firstRaw + line + reset, plain: firstPlain + line})
			} else {
				out = append(out, subLine{raw: contRaw + line + reset, plain: contPlain + line})
			}
		}
	}
	for bi := range sub.Blocks {
		b := &sub.Blocks[bi]
		switch b.K {
		case "task":
			parent := tr("主会话", "Parent")
			task := tr("任务", "task")
			headPlain := "  ▎ " + parent + " → " + name + "  " + task
			headRaw := accent + " ▎" + reset + " " + muted + parent + " → " + reset + subBright + subBold + name + reset + "  " + subDim + task + reset
			out = append(out, subLine{raw: headRaw, plain: headPlain})
			addWrapped(" "+accent+"▎"+reset+" ", "  ", " "+accent+"▎"+reset+" ", "  ", b.Text)
			out = append(out, subLine{})
		case "msg":
			from := b.From
			switch from {
			case "", "你", "you", "You":
				from = tr("你", "You")
			case "主会话", "main", "Main", "parent", "Parent":
				from = tr("主会话", "Parent")
			}
			state := ""
			switch b.State {
			case "queued":
				state = tr("下一步边界送达…", "Sends at next step…")
			case "delivered":
				state = tr("已送达", "Delivered")
			case "cancelled":
				state = tr("已取消", "Cancelled")
			case "failed":
				state = tr("发送失败", "Send failed")
			}
			suffix := ""
			if state != "" {
				suffix = "  " + state
			}
			headPlain := "  ▎ " + from + " → " + name + suffix
			headRaw := accent + " ▎" + reset + " " + muted + from + " → " + reset + subBright + name + reset + "  " + subDim + state + reset
			out = append(out, subLine{raw: headRaw, plain: headPlain})
			addWrapped(" "+accent+"▎"+reset+" ", "  ", " "+accent+"▎"+reset+" ", "  ", b.Text)
			out = append(out, subLine{})
		case "out":
			parent := tr("主会话", "parent")
			state := tr("已送达主会话", "Delivered to parent")
			if b.State == "queued" {
				state = tr("送达中…", "Sending…")
			} else if b.State == "failed" {
				state = tr("未送达", "Not delivered")
			}
			plain := "  ◇ " + name + " → " + parent + "  " + state
			raw := " " + subDim + "◇" + reset + " " + subBright + name + reset + " → " + parent + "  " + subDim + state + reset
			out = append(out, subLine{raw: raw, plain: plain})
			addWrapped(muted+" ", "  ", muted+"  ", "  ", b.Text)
			out = append(out, subLine{})
		case "say":
			if b.Report {
				report := tr("最终报告", "Final report")
				plain := "  ● " + name + "  " + report
				raw := " " + subDotColor(sub.State) + "●" + reset + " " + subBright + subBold + name + reset + "  " + subGreen + report + reset
				out = append(out, subLine{raw: raw, plain: plain})
				addWrapped("  ", "  ", "  ", "  ", b.Text)
			} else {
				addWrapped("  "+muted+name+reset+"  ", "  "+name+"  ", "    ", "    ", b.Text)
			}
			out = append(out, subLine{})
		case "group":
			open := subGroupOpen(st, sub, bi)
			state := "completed"
			for _, row := range b.Rows {
				if row.State == "running" {
					state = "running"
					break
				}
				if row.State == "fail" {
					state = "failed"
				} else if row.State == "waiting" && state != "failed" && state != "running" {
					state = "waiting"
				}
			}
			summary := subGroupSummary(b.Rows, en)
			mark := "▸"
			if open {
				mark = "▾"
			}
			ref := fmt.Sprintf("#%d %s", bi+1, mark)
			summaryRaw := subBright + summary + "  " + ref + reset
			if motion == "full" && state == "running" {
				summaryRaw = subShimmer(summary, now, 139, 153, 171, 255, 255, 255) + subBright + "  " + ref + reset
			}
			row := subSegs([]subSeg{
				subPlainSeg(" ", ""),
				subPlainSeg(subDotGlyph(state)+" ", subDotColorAt(state, motion, now)),
				{raw: summaryRaw, plain: summary + "  " + ref, hit: &subHit{kind: subHitGroup, sub: sub.ID, index: bi}},
			}, w)
			out = append(out, row)
			if open {
				for i, tool := range b.Rows {
					branch := "├"
					if i == len(b.Rows)-1 {
						branch = "└"
					}
					rowColor, rowGlyph := subDim, "○"
					switch tool.State {
					case "done":
						rowColor, rowGlyph = subGreen, "●"
					case "running":
						rowColor, rowGlyph = subDotColorAt("running", motion, now), "●"
					case "waiting":
						rowColor, rowGlyph = subDotColorAt("waiting", motion, now), "!"
					case "fail":
						rowColor, rowGlyph = subRed, "●"
					}
					extra := ""
					if tool.State == "running" && tool.Since > 0 {
						extra = fmtSubDur(now.UnixMilli() - tool.Since)
					}
					target := cut(tool.Target, max(4, w-20))
					targetRaw := subBright + target + reset
					if motion == "full" && tool.State == "running" {
						targetRaw = subShimmer(target, now, 139, 153, 171, 255, 255, 255)
					}
					plain := fmt.Sprintf("    %s %s %s %s", branch, rowGlyph, tool.Label, target)
					raw := "    " + subDim + branch + reset + " " + rowColor + rowGlyph + reset + " " + muted + tool.Label + reset + " " + targetRaw
					if extra != "" {
						plain += "  " + extra
						raw += "  " + subDim + extra + reset
					}
					out = append(out, subLine{raw: raw, plain: strings.TrimRight(plain, " ")})
					last := i == len(b.Rows)-1
					for j, line := range tool.Lines {
						if j >= 2 {
							break
						}
						lead, plainLead := "    "+subDim+"│"+reset+" "+subDim+"· "+reset, "    │ · "
						if last {
							lead, plainLead = "      "+subDim+"· "+reset, "      · "
						}
						out = append(out, subLine{
							raw:   lead + muted + cut(line, max(4, w-8)) + reset,
							plain: plainLead + line,
						})
					}
				}
			}
			out = append(out, subLine{})
		case "note":
			color := subDim
			switch b.Tone {
			case "error":
				color = subRed
			case "warn":
				color = subAmber
			}
			lines := subWrap(b.Text, max(8, w-6))
			for i, line := range lines {
				if i == 0 {
					out = append(out, subLine{raw: "  " + subDim + "· " + reset + color + line + reset, plain: "  · " + line})
				} else {
					out = append(out, subLine{raw: "    " + color + line + reset, plain: "    " + line})
				}
			}
			out = append(out, subLine{})
		}
	}
	if sub.Stream != "" {
		replying := tr("正在回复…", "Replying…")
		out = append(out, subLine{raw: " " + accent + "●" + reset + " " + muted + name + reset + "  " + subDim + replying + reset, plain: "  ● " + name + "  " + replying})
		addWrapped("  ", "  ", "  ", "  ", sub.Stream)
	}
	for len(out) > 0 && out[len(out)-1].plain == "" {
		out = out[:len(out)-1]
	}
	return out
}

func subLocalOption(label string, en bool) string {
	if en {
		return label
	}
	switch {
	case label == "Approve":
		return "允许"
	case label == "Deny":
		return "拒绝"
	case strings.HasPrefix(label, "Approve ") && strings.HasSuffix(label, " for this session"):
		return "本次对话允许"
	case label == "Confirm":
		return "确认"
	case label == "Cancel":
		return "取消"
	}
	return label
}

func subPromptLines(st *subsState, sub *subInfo, w int, en bool) []subLine {
	p := sub.Prompt
	if p == nil {
		st.promptID = ""
		st.promptInput = ""
		st.promptChoice = 0
		return nil
	}
	if st.promptID != p.ID {
		st.promptID = p.ID
		st.promptInput = ""
		st.promptChoice = p.Initial
		if st.promptChoice < 0 || st.promptChoice >= len(p.Options) {
			st.promptChoice = 0
		}
	}
	tr := func(zh, enText string) string {
		if en {
			return enText
		}
		return zh
	}
	var out []subLine
	bar := " " + subAmber + "▎" + reset + " "
	head := tr(" ! 子会话需要你处理", " ! Subsession needs your input")
	if p.Kind == "select" || (p.Kind == "input" && strings.Contains(strings.ToLower(p.Title), "allow")) {
		head = tr(" ! 需要你的批准", " ! Approval needed")
	} else if p.Kind == "input" {
		head = tr(" ? 子会话需要输入", " ? Subsession needs input")
	}
	out = append(out, subLine{raw: bar + subAmber + subBold + head + subBoldOff + reset, plain: "  " + head})
	titleLines := subWrap(p.Title, max(8, w-6))
	for _, line := range titleLines {
		out = append(out, subLine{raw: bar + subBright + line + reset, plain: "   " + line})
	}
	if p.Detail != "" && p.Detail != p.Title {
		details := subWrap(p.Detail, max(8, w-6))
		for _, line := range details {
			out = append(out, subLine{raw: bar + muted + line + reset, plain: "   " + line})
		}
	}
	if p.Kind == "input" {
		shown := st.promptInput
		if p.Secret {
			shown = strings.Repeat("•", utf8.RuneCountInString(shown))
		}
		raw := bar + accent + "❯ " + reset
		plain := "   ❯ "
		prefixW := ansi.StringWidth(plain)
		cursorCol := min(max(0, w-1), prefixW)
		if shown == "" && p.Placeholder != "" {
			raw += subDim + p.Placeholder + reset
			plain += p.Placeholder
		} else if shown != "" {
			shownText := subTail(shown, max(4, w-prefixW-1))
			raw += subBright + shownText + reset
			plain += shownText
			cursorCol = min(max(0, w-1), prefixW+ansi.StringWidth(shownText))
		}
		out = append(out, subLine{raw: raw, plain: plain, hasCursor: true, cursorCol: cursorCol})
		hint := tr("Enter 提交 · Esc 取消", "Enter submit · Esc cancel")
		if p.Secret {
			hint = tr("输入已隐藏 · Enter 提交 · Esc 取消", "Input hidden · Enter submit · Esc cancel")
		}
		out = append(out, subLine{raw: bar + subDim + hint + reset, plain: "   " + hint})
		return out
	}
	opts := p.Options
	if p.Kind == "unsupported" {
		opts = []subOption{{Label: "Deny"}}
	}
	if len(opts) > 0 {
		// Wrap complete choices so the keyboard cannot select an offscreen option.
		for i, opt := range opts {
			label := "[ " + subLocalOption(opt.Label, en) + " ]"
			style := panelBG + muted
			if i == st.promptChoice {
				style = selectedBG + pale + subBold
			}
			for _, line := range subWrap(label, w-3) {
				out = append(out, subSegs([]subSeg{
					{raw: bar, plain: "   "},
					subClickSeg(line, style, subHitOption, sub.ID, i),
				}, w))
			}
		}
	}
	hint := tr("↑↓ 选择 · Enter 确认 · Esc 取消", "↑↓ select · Enter confirm · Esc cancel")
	if p.Kind == "unsupported" {
		hint = tr("Enter 或 Esc 拒绝 · 子会话会收到已取消", "Enter or Esc declines · subsession is told it was cancelled")
	}
	out = append(out, subLine{raw: bar + subDim + hint + reset, plain: "   " + hint})
	return out
}

// --- child view layout -------------------------------------------------------

func (a *app) subsessionRows(t *tab) []string {
	if t == nil || t.vt == nil || t.subs.view == "" {
		return nil
	}
	sub := subByID(t.subs.data, t.subs.view)
	if sub == nil {
		return nil
	}
	t.subs.visibleRequest = ""
	t.subs.hits = nil
	t.subs.cursorValid = false
	w, h := a.w, a.h
	if w < 10 || h < 3 {
		return nil
	}
	st := &t.subs
	st.lastPaint = time.Now()
	now := time.Now()
	motion := subMotionMode(a.settings.appearance.Motion)
	en := uiLanguage == "en"
	name := sub.Name
	if name == "" {
		name = sub.ID
	}

	// Header line 1: back, title, then status / stop / sibling navigation.
	backLabel, sep := " ← 主会话", "  /  "
	if en {
		backLabel = " ← Parent"
	}
	if w < 32 {
		backLabel, sep = " ←", ""
	}
	left := []subSeg{
		subClickSeg(backLabel, muted, subHitBack, sub.ID, 0),
	}
	if sep != "" {
		left = append(left, subPlainSeg(sep, subDim))
	}
	left = append(left, subPlainSeg(" "+cut(name, 28), subBright+subBold))
	var right []subSeg
	stateText := subStateText(sub, now, en)
	right = append(right, subSeg{
		raw:   subDotColorAt(sub.State, motion, now) + subDotGlyph(sub.State) + reset + " " + subDotColor(sub.State) + stateText + reset,
		plain: subDotGlyph(sub.State) + " " + stateText,
	})
	if sub.State == "running" || sub.State == "waiting" {
		stopLabel := "  ■ 停止"
		if en {
			stopLabel = "  ■ Stop"
		}
		if w < 18 {
			stopLabel = " ■"
		}
		right = append(right, subClickSeg(stopLabel, "\x1b[38;2;205;183;182m", subHitStop, sub.ID, 0))
	}
	siblings := t.subs.data.Subs
	idx := 0
	for i := range siblings {
		if siblings[i].ID == sub.ID {
			idx = i
			break
		}
	}
	if len(siblings) > 1 {
		right = append(right, subClickSeg("  ‹", muted, subHitPrev, sub.ID, 0))
		right = append(right, subPlainSeg(fmt.Sprintf(" %d/%d ", idx+1, len(siblings)), subDim))
		right = append(right, subClickSeg("› ", muted, subHitNext, sub.ID, 0))
	}
	h1 := subBetween(left, right, len(left)-1, w)

	// Header line 2: actual model & effort, current activity, context size.
	doing := sub.StateText(now, en)
	doingRaw := muted + doing + reset
	if sub.State == "running" && motion != "off" {
		if motion == "full" {
			doingRaw = subShimmer(doing, now, 139, 153, 171, 255, 255, 255)
		} else {
			doingRaw = subShimmer(doing, now, 137, 137, 137, 215, 225, 237)
		}
	}
	left2 := []subSeg{
		subPlainSeg(" ", ""),
		subPlainSeg(subShortModel(sub.Model)+" · "+subEffortText(sub), subBright),
		subPlainSeg("  ·  ", subDim),
		{raw: " " + doingRaw, plain: " " + doing},
	}
	var right2 []subSeg
	if sub.ContextCount > 0 {
		contextLabel := fmt.Sprintf("上下文 %d 条 ", sub.ContextCount)
		if en {
			contextLabel = fmt.Sprintf("context %d msgs ", sub.ContextCount)
		}
		right2 = append(right2, subPlainSeg(contextLabel, subDim))
	}
	h2 := subBetween(left2, right2, 3, w)

	header := []subLine{h1, h2}
	body := subBlockLines(st, sub, w, en, now, motion)
	prompt := subPromptLines(st, sub, w, en)
	composer := a.subComposerLines(t, sub, w)
	bodyH := h - len(header) - len(prompt) - len(composer)
	if bodyH < 1 && len(composer) > 1 {
		// Drop the separator and hint first: the input line stays usable.
		if len(composer) >= 3 {
			composer = []subLine{composer[1]}
		} else {
			composer = composer[:1]
		}
		bodyH = h - len(header) - len(prompt) - len(composer)
	}
	if sub.Prompt != nil {
		if bodyH < 0 {
			prompt = nil
			composer = []subLine{{raw: local("放大窗口查看请求 · Esc 拒绝", "Resize to review · Esc declines")}}
			bodyH = h - len(header) - len(composer)
		} else {
			st.visibleRequest = sub.Prompt.ID
		}
	}
	if bodyH < 0 {
		prompt = nil
		bodyH = h - len(header) - len(composer)
	}
	if bodyH < 0 {
		bodyH = 0
	}
	maxTop := max(0, len(body)-bodyH)
	if st.follow {
		st.top = maxTop
	}
	st.top = max(0, min(st.top, maxTop))
	st.bodyRows, st.bodyCount = bodyH, len(body)

	rows := make([]string, h)
	place := func(row int, line subLine) {
		if row < 0 || row >= h {
			return
		}
		rows[row] = cut(line.raw, w)
		if line.hasCursor {
			st.cursorRow = row
			st.cursorCol = line.cursorCol
			st.cursorValid = true
		}
		for _, hit := range line.hits {
			hit.row = row
			st.hits = append(st.hits, hit)
		}
	}
	y := 0
	for _, line := range header {
		place(y, line)
		y++
	}
	for i := 0; i < bodyH; i++ {
		idx := st.top + i
		if idx >= 0 && idx < len(body) {
			place(y+i, body[idx])
		}
	}
	y += bodyH
	for _, line := range prompt {
		place(y, line)
		y++
	}
	for _, line := range composer {
		if y >= h {
			break
		}
		place(y, line)
		y++
	}
	return rows
}

// StateText is the short "what is happening" line under the child header.
func (s *subInfo) StateText(now time.Time, en bool) string {
	switch s.State {
	case "running":
		act := s.Activity
		if act == "" {
			if en {
				act = "working…"
			} else {
				act = "正在执行…"
			}
		}
		return act
	case "waiting":
		if s.Prompt != nil {
			line := subFirstLine(s.Prompt.Title)
			if line != "" {
				if en {
					return "waiting for approval: " + line
				}
				return "等待批准：" + line
			}
		}
		return s.Activity
	case "completed":
		line := subFirstLine(s.Report)
		if line == "" {
			if en {
				return "completed"
			}
			return "已完成"
		}
		return line
	case "failed":
		line := subFirstLine(s.Error)
		if line == "" {
			line = subFirstLine(s.Report)
		}
		return line
	default:
		line := subFirstLine(s.Report)
		if line == "" {
			if en {
				return "cancelled"
			}
			return "已取消"
		}
		return line
	}
}

func (a *app) subComposerLines(t *tab, sub *subInfo, w int) []subLine {
	st := &t.subs
	if st.drafts == nil {
		st.drafts = map[string]string{}
	}
	draft := st.drafts[sub.ID]
	en := uiLanguage == "en"
	placeholder := "发消息给 " + sub.Name
	hint := "Enter 发送"
	if en {
		placeholder = "Message " + sub.Name
		hint = "Enter send"
	}
	switch sub.State {
	case "running":
		if en {
			placeholder = "Message " + sub.Name + " (delivers at next step)"
		} else {
			placeholder = "发消息给 " + sub.Name + "（运行中，空闲时送达）"
		}
	case "waiting":
		if en {
			placeholder = "Message " + sub.Name + " (handle request above first)"
		} else {
			placeholder = "发消息给 " + sub.Name + "（需先处理上方请求）"
		}
	case "completed", "cancelled", "failed":
		if en {
			placeholder = "Continue with " + sub.Name + "…"
			hint = "Enter send · keeps context"
		} else {
			placeholder = "继续发消息给 " + sub.Name + "…"
			hint = "Enter 发送 · 保留上下文"
		}
	}
	prefixRaw := panelBG + accent + " ❯ " + reset
	prefixW := 3
	room := max(4, w-prefixW-1)
	var shownRaw string
	cursorCol := min(max(0, w-1), prefixW)
	if draft == "" {
		shownRaw = subDim + cut(placeholder, room) + reset
	} else {
		text := subTail(draft, room)
		shownRaw = subBright + text + reset
		cursorCol = min(max(0, w-1), prefixW+ansi.StringWidth(text))
	}
	inputLine := fillLine(prefixRaw+panelBG+shownRaw+reset+panelBG, w) + reset

	left := []subSeg{subPlainSeg(" "+hint, subDim)}
	rightText := "Esc 返回主会话 "
	if en {
		rightText = "Esc back "
	}
	right := []subSeg{subPlainSeg(rightText, subDim)}
	hintLine := subBetween(left, right, 0, w)
	rule := strings.Repeat("─", max(0, w))
	separator := subLine{raw: subDim + rule + reset, plain: rule}
	return []subLine{separator, {raw: inputLine, hasCursor: sub.Prompt == nil, cursorCol: cursorCol}, hintLine}
}

// --- key / mouse input -------------------------------------------------------

func (a *app) subPromptTarget(st *subsState, sub *subInfo) *string {
	if sub.Prompt != nil && sub.Prompt.Kind == "input" {
		return &st.promptInput
	}
	return nil
}

func (a *app) subDraftValue(t *tab, sub *subInfo) (string, func(string)) {
	st := &t.subs
	if target := a.subPromptTarget(st, sub); target != nil {
		return st.promptInput, func(v string) { st.promptInput = v }
	}
	if st.drafts == nil {
		st.drafts = map[string]string{}
	}
	return st.drafts[sub.ID], func(v string) { st.drafts[sub.ID] = v }
}

func (a *app) subCancelPrompt(t *tab, sub *subInfo) {
	if sub == nil || sub.Prompt == nil {
		return
	}
	a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": sub.Prompt.ID, "cancelled": true})
	t.subs.promptInput = ""
}

func (a *app) subSubmitPrompt(t *tab, sub *subInfo) {
	p := sub.Prompt
	if p == nil {
		return
	}
	st := &t.subs
	if st.visibleRequest == "" || st.visibleRequest != p.ID {
		a.alert(local("请先查看完整请求", "Review the full request first"))
		return
	}
	if p.Kind == "input" {
		a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": p.ID, "value": st.promptInput})
		st.promptInput = ""
		return
	}
	if p.Kind == "unsupported" {
		a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": p.ID, "cancelled": true})
		return
	}
	idx := st.promptChoice
	if idx < 0 || idx >= len(p.Options) {
		idx = 0
	}
	a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": p.ID, "index": idx})
}

func (a *app) subSubmitDraft(t *tab, sub *subInfo) {
	if sub == nil {
		return
	}
	st := &t.subs
	if st.drafts == nil {
		st.drafts = map[string]string{}
	}
	text := strings.TrimSpace(st.drafts[sub.ID])
	if text == "" {
		return
	}
	st.drafts[sub.ID] = ""
	st.follow = true
	a.subCommand(t, map[string]any{"op": "send", "sub": sub.ID, "text": text})
}

func (a *app) subScroll(t *tab, delta int) {
	st := &t.subs
	maxTop := max(0, st.bodyCount-st.bodyRows)
	if delta < 0 {
		st.follow = false
	}
	st.top = max(0, min(maxTop, st.top+delta))
	if st.top >= maxTop {
		st.follow = true
	}
	a.dirty = true
}

// subKeyParent handles Alt+J in the ordinary parent view: open the first
// waiting or running subsession, or the first one when all are settled.
func (a *app) subKeyParent(k press) bool {
	t := a.active
	if t == nil || t.vt == nil || t.subs.view != "" || t.vt.IsAltScreen() || a.page != nil || a.shown != nil {
		return false
	}
	if a.activePrompt() != nil || a.pasting {
		return false
	}
	c, one := readChord(k.seq)
	if !one || c != (chord{'j', altMod}) {
		return false
	}
	// The widget is painted by OMP before the launcher's next snapshot poll.
	// Refresh here so Alt+J works the instant the first row appears.
	a.pollSubsessions()
	if !t.subs.data.SubsEnabled() {
		return false
	}
	subs := t.subs.data.Subs
	pick := ""
	for _, sub := range subs {
		if sub.State == "waiting" || sub.State == "running" {
			pick = sub.ID
			break
		}
	}
	if pick == "" {
		pick = subs[0].ID
	}
	a.openSub(t, pick)
	return true
}

// SubsEnabled reports whether the snapshot carries at least one subsession.
func (s subSnapshot) SubsEnabled() bool { return len(s.Subs) > 0 }

// subKey handles keys while a child view is in front. It returns true when
// the key belonged to that view.
func (a *app) subKey(k press) bool {
	t := a.active
	if t == nil || t.channel == "" || t.subs.view == "" || a.page != nil || a.activePrompt() != nil {
		return false
	}
	if a.side.focus {
		return false
	}
	if a.side.open && a.side.width == a.total {
		return false
	}
	sub := subByID(t.subs.data, t.subs.view)
	if sub == nil {
		return false
	}
	st := &t.subs
	val, setVal := a.subDraftValue(t, sub)
	if a.pasting {
		setVal(val + subInputText(string(k.seq)))
		a.dirty = true
		return true
	}
	c, one := readChord(k.seq)
	scroll := a.scrollKey(k.seq)
	prompt := sub.Prompt
	if isEsc(k.seq) {
		if prompt != nil {
			a.subCancelPrompt(t, sub)
		} else {
			t.subs.closeView()
			a.dirty = true
			a.barDirty = true
		}
		return true
	}
	if one && c == (chord{'j', altMod}) {
		a.subSibling(t, 1)
		return true
	}
	up := (one && c == chord{keyUp, 0}) || scroll == pageUp
	down := (one && c == chord{keyDown, 0}) || scroll == pageDown
	if one && c.key == keyPageUp {
		up = true
	}
	if one && c.key == keyPageDown {
		down = true
	}
	if one && c.key == keyHome && c.mods == 0 {
		st.follow = false
		st.top = 0
		a.dirty = true
		return true
	}
	if one && c.key == keyEnd && c.mods == 0 {
		st.follow = true
		a.dirty = true
		return true
	}
	if up || down {
		if prompt != nil && (prompt.Kind == "select" || prompt.Kind == "confirm" || prompt.Kind == "unsupported") {
			if len(prompt.Options) > 0 {
				step := 1
				if up {
					step = -1
				}
				st.promptChoice = (st.promptChoice + step + len(prompt.Options)) % len(prompt.Options)
				if prompt.Kind == "unsupported" {
					st.promptChoice = 0
				}
				a.dirty = true
				return true
			}
		}
		step := 1
		if up {
			step = -1
		}
		if scroll == pageUp || scroll == pageDown || (one && (c.key == keyPageUp || c.key == keyPageDown)) {
			step *= max(1, st.bodyRows-1)
		}
		a.subScroll(t, step)
		return true
	}
	if one && c.key == keyTab && prompt != nil && len(prompt.Options) > 0 && prompt.Kind != "input" && prompt.Kind != "unsupported" {
		step := 1
		if c.mods == shiftMod {
			step = -1
		}
		st.promptChoice = (st.promptChoice + step + len(prompt.Options)) % len(prompt.Options)
		a.dirty = true
		return true
	}
	if one && c.key == keyEnter && c.mods == 0 {
		if prompt != nil {
			a.subSubmitPrompt(t, sub)
		} else {
			a.subSubmitDraft(t, sub)
		}
		return true
	}
	if one && (c.key == keyBackspace || (c.key == 'h' && c.mods == ctrlMod) || (c.key == '8' && c.mods == ctrlMod)) {
		if r := []rune(val); len(r) > 0 {
			setVal(string(r[:len(r)-1]))
			a.dirty = true
		}
		return true
	}
	if one && c.key == 'u' && c.mods == ctrlMod {
		setVal("")
		a.dirty = true
		return true
	}
	if one {
		if c.key >= 32 && c.mods&(ctrlMod|altMod|superMod) == 0 {
			if extended(k.seq) {
				setVal(val + string(c.key))
			} else {
				setVal(val + subInputText(string(k.seq)))
			}
			a.dirty = true
		}
		return true
	}
	// A run of printable text arrives as one press.
	setVal(val + subInputText(string(k.seq)))
	a.dirty = true
	return true
}

func (a *app) subHitAt(st *subsState, row, x int) (subHit, bool) {
	for _, h := range st.hits {
		if h.row == row && x >= h.from && x <= h.to {
			return h, true
		}
	}
	return subHit{}, false
}

func (a *app) subMouse(p pointer) bool {
	t := a.active
	if t == nil || t.subs.view == "" || subByID(t.subs.data, t.subs.view) == nil {
		return false
	}
	if a.page != nil || p.y <= a.barRows() {
		return false
	}
	// panelMouse has already consumed sidebar clicks and translated x.
	if p.release {
		return true
	}
	if p.code == 64 || p.code == 65 {
		step := a.settings.scrolling.lines()
		if p.code == 64 {
			step = -step
		}
		a.subScroll(t, step)
		return true
	}
	if p.code != 0 {
		return true
	}
	sub := subByID(t.subs.data, t.subs.view)
	row, x := a.paneY(p.y), p.x-1
	hit, ok := a.subHitAt(&t.subs, row, x)
	if !ok {
		return true
	}
	switch hit.kind {
	case subHitBack:
		t.subs.closeView()
		a.dirty = true
		a.barDirty = true
	case subHitPrev:
		a.subSibling(t, -1)
	case subHitNext:
		a.subSibling(t, 1)
	case subHitStop:
		a.subCommand(t, map[string]any{"op": "stop", "sub": sub.ID})
	case subHitGroup:
		key := fmt.Sprintf("%s:%d", sub.ID, hit.index)
		if t.subs.expanded == nil {
			t.subs.expanded = map[string]bool{}
		}
		t.subs.expanded[key] = !subGroupOpen(&t.subs, sub, hit.index)
		a.dirty = true
	case subHitOption:
		if sub.Prompt == nil || t.subs.visibleRequest == "" || t.subs.visibleRequest != sub.Prompt.ID {
			return true
		}
		if sub.Prompt.Kind == "unsupported" {
			a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": sub.Prompt.ID, "cancelled": true})
		} else if sub.Prompt.Kind == "select" || sub.Prompt.Kind == "confirm" {
			a.subCommand(t, map[string]any{"op": "answer", "sub": sub.ID, "request": sub.Prompt.ID, "index": hit.index})
		}
	}
	return true
}

// subWidgetClick opens the subsession whose widget row (or report header) was
// clicked in the ordinary parent view. Markers end in "#s3 ▸".
func (a *app) subWidgetClick(p pointer, pressed []string) bool {
	t := a.active
	if t == nil || t.subs.view != "" || t.vt == nil || t.vt.IsAltScreen() || p.y <= a.barRows() {
		return false
	}
	row := a.paneY(p.y)
	if row < 0 || row >= len(a.frames) {
		return false
	}
	line := a.paneText(a.frames[row])
	m := subMarker.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	if len(pressed) != len(a.frames) || !slices.Equal(subMarker.FindStringSubmatch(a.paneText(pressed[row])), m) {
		return false
	}
	ref := 0
	for _, r := range m[1] {
		ref = ref*10 + int(r-'0')
	}
	sub := subByRef(t.subs.data, ref)
	if sub == nil {
		// OMP may paint the widget a moment before the launcher reads .subs.
		a.pollSubsessions()
		sub = subByRef(t.subs.data, ref)
	}
	if sub == nil {
		return false
	}
	a.openSub(t, sub.ID)
	return true
}

package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
)

//go:embed girl_art.json.gz
var girlArtGZ []byte

//go:embed girl_pet.json
var girlPetJSON []byte

const (
	girlModeAuto    = "auto"
	girlModeWelcome = "welcome"
	girlModePet     = "pet"
	girlModeOff     = "off"
)

var girlQuadChars = [16]string{
	" ", "▘", "▝", "▀",
	"▖", "▌", "▞", "▛",
	"▗", "▚", "▐", "▜",
	"▄", "▙", "▟", "█",
}

// girlSpan is one contiguous horizontal opaque run on a sprite row.
// Transparent cells between runs are omitted so underlying terminal content
// remains completely visible during compositing.
type girlSpan struct {
	start int
	width int
	ansi  string
}

type girlSprite struct {
	cols int
	rows int
	// lines[y] holds the opaque spans for row y.
	lines [][]girlSpan
}

type girlTimelineStep struct {
	Frame string `json:"frame"`
	Ms    int    `json:"ms"`
}

type girlIdleSeq struct {
	Name   string             `json:"name"`
	Weight int                `json:"weight"`
	Steps  []girlTimelineStep `json:"steps"`
}

type girlIdleSpec struct {
	BaseFrame     string        `json:"baseFrame"`
	Sequences     []girlIdleSeq `json:"sequences"`
	MinIntervalMs int           `json:"minIntervalMs"`
	MaxIntervalMs int           `json:"maxIntervalMs"`
}

type girlAmbientSpec struct {
	Frames []string `json:"frames"`
	StepMs int      `json:"stepMs"`
}

type girlPackedFrame struct {
	Raw  string   `json:"raw"`
	Base string   `json:"base"`
	P    [][4]int `json:"p"`
}

type girlTierPayload struct {
	Cols    int                        `json:"cols"`
	Rows    int                        `json:"rows"`
	Palette []string                   `json:"palette"`
	Frames  map[string]girlPackedFrame `json:"frames"`
}

type girlArtPayload struct {
	Entrance []girlTimelineStep         `json:"entrance"`
	Ambient  girlAmbientSpec            `json:"ambient"`
	Idle     girlIdleSpec               `json:"idle"`
	KeyPoses []string                   `json:"keyPoses"`
	Tiers    map[string]girlTierPayload `json:"tiers"`
}

type girlPetPayload struct {
	Width   int                 `json:"width"`
	Height  int                 `json:"height"`
	Palette map[string]string   `json:"palette"`
	Sprites map[string][]string `json:"sprites"`
}

type girlTierDecoded struct {
	cols   int
	rows   int
	rgb    [][3]uint8
	frames map[string][]byte // flat 3-byte triples: mask, fgIdx, bgIdx
	cache  map[string]*girlSprite
}

type girlAtlas struct {
	entrance []girlTimelineStep
	ambient  girlAmbientSpec
	idle     girlIdleSpec
	tiers    map[string]*girlTierDecoded

	petW       int
	petRows    int
	petRight   map[string]*girlSprite
	petLeft    map[string]*girlSprite
	loadErr    error
	cacheGuard sync.Mutex
}

var (
	girlAtlasOnce sync.Once
	girlAtlasData *girlAtlas
)

func girlParseHexRGB(hex string) [3]uint8 {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return [3]uint8{}
	}
	var r, g, b uint8
	_, _ = fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
	return [3]uint8{r, g, b}
}

func loadGirlAtlas() *girlAtlas {
	girlAtlasOnce.Do(func() {
		atlas := &girlAtlas{
			tiers:    map[string]*girlTierDecoded{},
			petRight: map[string]*girlSprite{},
			petLeft:  map[string]*girlSprite{},
		}

		// 1. Decode embedded welcome portrait tiers
		gz, err := gzip.NewReader(bytes.NewReader(girlArtGZ))
		if err != nil {
			atlas.loadErr = err
			girlAtlasData = atlas
			return
		}
		rawArt, err := io.ReadAll(gz)
		_ = gz.Close()
		if err != nil {
			atlas.loadErr = err
			girlAtlasData = atlas
			return
		}
		var art girlArtPayload
		if err := json.Unmarshal(rawArt, &art); err != nil {
			atlas.loadErr = err
			girlAtlasData = atlas
			return
		}
		atlas.entrance = art.Entrance
		atlas.ambient = art.Ambient
		atlas.idle = art.Idle

		for tierID, tp := range art.Tiers {
			rgb := make([][3]uint8, len(tp.Palette))
			for i, hx := range tp.Palette {
				rgb[i] = girlParseHexRGB(hx)
			}
			td := &girlTierDecoded{
				cols:   tp.Cols,
				rows:   tp.Rows,
				rgb:    rgb,
				frames: map[string][]byte{},
				cache:  map[string]*girlSprite{},
			}
			var resolve func(id string) []byte
			resolve = func(id string) []byte {
				if buf, ok := td.frames[id]; ok {
					return buf
				}
				spec, ok := tp.Frames[id]
				if !ok {
					return nil
				}
				if spec.Raw != "" {
					b, err := base64.StdEncoding.DecodeString(spec.Raw)
					if err != nil {
						return nil
					}
					td.frames[id] = b
					return b
				}
				base := resolve(spec.Base)
				if base == nil {
					return nil
				}
				cp := make([]byte, len(base))
				copy(cp, base)
				for _, patch := range spec.P {
					off := patch[0] * 3
					if off >= 0 && off+2 < len(cp) {
						cp[off] = byte(patch[1])
						cp[off+1] = byte(patch[2])
						cp[off+2] = byte(patch[3])
					}
				}
				td.frames[id] = cp
				return cp
			}
			for fid := range tp.Frames {
				resolve(fid)
			}
			atlas.tiers[tierID] = td
		}

		// 2. Decode embedded mini chibi rooftop pet sprites
		var pet girlPetPayload
		if err := json.Unmarshal(girlPetJSON, &pet); err != nil {
			atlas.loadErr = err
			girlAtlasData = atlas
			return
		}
		atlas.petW = pet.Width
		atlas.petRows = pet.Height / 2
		palRGB := map[byte][3]uint8{}
		for k, v := range pet.Palette {
			if len(k) == 1 {
				palRGB[k[0]] = girlParseHexRGB(v)
			}
		}
		for name, grid := range pet.Sprites {
			atlas.petRight[name] = compilePetSprite(grid, pet.Width, pet.Height, palRGB, false)
			atlas.petLeft[name] = compilePetSprite(grid, pet.Width, pet.Height, palRGB, true)
		}

		girlAtlasData = atlas
	})
	return girlAtlasData
}

func (a *girlAtlas) portraitSprite(tierID, frameID string) *girlSprite {
	if a == nil || a.loadErr != nil {
		return nil
	}
	td, ok := a.tiers[tierID]
	if !ok {
		return nil
	}
	a.cacheGuard.Lock()
	defer a.cacheGuard.Unlock()
	if sp, ok := td.cache[frameID]; ok {
		return sp
	}
	buf := td.frames[frameID]
	if buf == nil {
		buf = td.frames["side_3q"]
	}
	if buf == nil {
		return nil
	}
	lines := make([][]girlSpan, td.rows)
	for r := 0; r < td.rows; r++ {
		var spans []girlSpan
		c := 0
		for c < td.cols {
			off := (r*td.cols + c) * 3
			mask, fg, bg := buf[off], buf[off+1], buf[off+2]
			if mask == 0 || (fg == 255 && bg == 255) {
				c++
				continue
			}
			start := c
			var sb strings.Builder
			lastFg, lastBg := -2, -2
			for c < td.cols {
				o := (r*td.cols + c) * 3
				m, f, b := buf[o], buf[o+1], buf[o+2]
				if m == 0 || (f == 255 && b == 255) {
					break
				}
				fi, bi := int(f), int(b)
				if fi != lastFg || bi != lastBg {
					sb.WriteString("\x1b[")
					wrote := false
					if fi != lastFg {
						if fi == 255 {
							sb.WriteString("39")
						} else {
							rgb := td.rgb[fi]
							fmt.Fprintf(&sb, "38;2;%d;%d;%d", rgb[0], rgb[1], rgb[2])
						}
						lastFg = fi
						wrote = true
					}
					if bi != lastBg {
						if wrote {
							sb.WriteByte(';')
						}
						if bi == 255 {
							sb.WriteString("49")
						} else {
							rgb := td.rgb[bi]
							fmt.Fprintf(&sb, "48;2;%d;%d;%d", rgb[0], rgb[1], rgb[2])
						}
						lastBg = bi
					}
					sb.WriteByte('m')
				}
				sb.WriteString(girlQuadChars[m&15])
				c++
			}
			sb.WriteString("\x1b[39;49m")
			spans = append(spans, girlSpan{start: start, width: c - start, ansi: sb.String()})
		}
		lines[r] = spans
	}
	sp := &girlSprite{cols: td.cols, rows: td.rows, lines: lines}
	td.cache[frameID] = sp
	return sp
}

func compilePetSprite(grid []string, w, h int, pal map[byte][3]uint8, flipX bool) *girlSprite {
	rows := h / 2
	lines := make([][]girlSpan, rows)
	for r := 0; r < rows; r++ {
		top := grid[r*2]
		bot := grid[r*2+1]
		var spans []girlSpan
		x := 0
		for x < w {
			sx := x
			if flipX {
				sx = w - 1 - x
			}
			tc, bc := top[sx], bot[sx]
			_, tOk := pal[tc]
			_, bOk := pal[bc]
			if !tOk && !bOk {
				x++
				continue
			}
			start := x
			var sb strings.Builder
			lastFg, lastBg := "", ""
			for x < w {
				sx = x
				if flipX {
					sx = w - 1 - x
				}
				tc, bc = top[sx], bot[sx]
				trgb, tOk := pal[tc]
				brgb, bOk := pal[bc]
				if !tOk && !bOk {
					break
				}
				var ch, fg, bg string
				switch {
				case tOk && !bOk:
					ch = "▀"
					fg = fmt.Sprintf("38;2;%d;%d;%d", trgb[0], trgb[1], trgb[2])
					bg = "49"
				case !tOk && bOk:
					ch = "▄"
					fg = fmt.Sprintf("38;2;%d;%d;%d", brgb[0], brgb[1], brgb[2])
					bg = "49"
				default:
					ch = "▀"
					fg = fmt.Sprintf("38;2;%d;%d;%d", trgb[0], trgb[1], trgb[2])
					bg = fmt.Sprintf("48;2;%d;%d;%d", brgb[0], brgb[1], brgb[2])
				}
				if fg != lastFg || bg != lastBg {
					sb.WriteString("\x1b[")
					wrote := false
					if fg != lastFg {
						sb.WriteString(fg)
						lastFg = fg
						wrote = true
					}
					if bg != lastBg {
						if wrote {
							sb.WriteByte(';')
						}
						sb.WriteString(bg)
						lastBg = bg
					}
					sb.WriteByte('m')
				}
				sb.WriteString(ch)
				x++
			}
			sb.WriteString("\x1b[39;49m")
			spans = append(spans, girlSpan{start: start, width: x - start, ansi: sb.String()})
		}
		lines[r] = spans
	}
	return &girlSprite{cols: w, rows: rows, lines: lines}
}

// compositeTransparentRuns paints only the opaque sprite spans onto base,
// preserving underlying terminal cells everywhere else with zero box artifacts.
func compositeTransparentRuns(base string, left int, runs []girlSpan, totalW int) string {
	if totalW <= 0 || len(runs) == 0 {
		return base
	}
	var b strings.Builder
	cur := 0
	for _, span := range runs {
		s := left + span.start
		e := s + span.width
		if e <= 0 || s >= totalW {
			continue
		}
		clipL := 0
		if s < 0 {
			clipL = -s
			s = 0
		}
		clipW := span.width - clipL
		if s+clipW > totalW {
			clipW = totalW - s
		}
		if clipW <= 0 {
			continue
		}
		if s > cur {
			seg := ansi.Cut(base, cur, s)
			b.WriteString(seg)
			if pad := s - cur - ansi.StringWidth(seg); pad > 0 {
				b.WriteString(reset)
				b.WriteString(strings.Repeat(" ", pad))
			}
			cur = s
		}
		b.WriteString(reset)
		if clipL == 0 && clipW == span.width {
			b.WriteString(span.ansi)
		} else {
			b.WriteString(ansi.Cut(span.ansi, clipL, clipL+clipW))
		}
		b.WriteString(reset)
		cur = s + clipW
	}
	if cur < totalW {
		tail := ansi.Cut(base, cur, totalW)
		if tail != "" {
			b.WriteString(tail)
		}
	}
	return b.String()
}

// regionHasText reports whether any non-whitespace character occupies the
// target rectangle on lines, ensuring the welcome portrait never covers chat.
func regionHasText(lines []string, top, left, width, height int) bool {
	if top < 0 {
		top = 0
	}
	endY := min(len(lines), top+height)
	for y := top; y < endY; y++ {
		seg := ansi.Strip(ansi.Cut(lines[y], left, left+width))
		if strings.TrimSpace(seg) != "" {
			return true
		}
	}
	return false
}

// girlStage holds the per-app compositor state for the Welcome portrait and
// Mini Chibi Rooftop Pet.
type girlStage struct {
	mode       string // "auto", "welcome", "pet", "off"
	activeKind string // "welcome" or "pet" (last actually rendered kind, keeps tickGirl in sync)
	rng        *rand.Rand

	// Welcome portrait animation state
	welcomeTab      *tab
	welcomePhase    string // "entrance", "ambient", "idle_action"
	welcomeStartAt  time.Time
	welcomeSlideCol int // smooth ease-out entrance slide-in offset
	entranceIdx     int
	waveIdx         int
	idleSeq         *girlIdleSeq
	idleStepIdx     int
	welcomeFrame    string
	nextWelcomeAt   time.Time
	nextIdleAt      time.Time

	// Mini chibi rooftop pet state
	petX         int
	petFacing    int // -1 left, +1 right
	petActivity  string
	petSession   string // "idle", "typing", "working", "waiting", "done"
	petPrevBusy  bool
	petTick      int
	petStateTick int
	petStateDur  int
	petIdleTicks int
	petCelebrate int
	petTargetX   int
	nextPetAt    time.Time

	// Last painted sprite hitbox & clean underlying pane rows so text selection
	// never copies sprite pixels and mouse hover lets Shiori step aside.
	paintedTab  *tab
	underTop    int
	underRows   []string
	hitTab      *tab
	hitLeft     int
	hitTop      int
	hitCols     int
	hitRows     int
	hoverHidden bool
}

func (g *girlStage) clearHit() {
	g.hitTab = nil
	g.hitLeft, g.hitTop, g.hitCols, g.hitRows = 0, 0, 0, 0
	g.hoverHidden = false
}

func normalizeGirlMode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case girlModeWelcome:
		return girlModeWelcome
	case girlModePet, "mini", "chibi":
		return girlModePet
	case girlModeOff, "none", "0", "false":
		return girlModeOff
	case girlModeAuto, "on", "1", "true", "":
		return girlModeAuto
	default:
		return girlModeAuto
	}
}

func newGirlStage(mode string) girlStage {
	gs := girlStage{
		mode:        normalizeGirlMode(mode),
		rng:         rand.New(rand.NewSource(time.Now().UnixNano())),
		petX:        48,
		petFacing:   -1,
		petActivity: "walk",
		petSession:  "idle",
		petStateDur: 18,
	}
	return gs
}

func (g *girlStage) ensureInit() {
	if g.mode == "" {
		env := os.Getenv("OMP_TABS_GIRL")
		if env == "" {
			g.mode = girlModeAuto
		} else {
			g.mode = normalizeGirlMode(env)
		}
	}
	if g.rng == nil {
		g.rng = rand.New(rand.NewSource(1729))
	}
	if g.petFacing == 0 {
		g.petFacing = -1
	}
	if g.petActivity == "" {
		g.petActivity = "walk"
		g.petStateDur = 18
	}
}

func (g *girlStage) resetWelcome(t *tab, now time.Time, atlas *girlAtlas) {
	g.welcomeTab = t
	g.welcomePhase = "entrance"
	g.welcomeStartAt = now
	g.welcomeSlideCol = 6
	g.entranceIdx = 0
	g.waveIdx = 0
	g.idleSeq = nil
	g.idleStepIdx = 0
	if len(atlas.entrance) > 0 {
		g.welcomeFrame = atlas.entrance[0].Frame
		ms := atlas.entrance[0].Ms
		if ms > 0 {
			g.nextWelcomeAt = now.Add(time.Duration(ms) * time.Millisecond)
		} else {
			g.enterAmbient(now, atlas)
		}
	} else {
		g.welcomeFrame = "side_3q"
		g.enterAmbient(now, atlas)
	}
}

func (g *girlStage) enterAmbient(now time.Time, atlas *girlAtlas) {
	g.welcomePhase = "ambient"
	g.idleSeq = nil
	if len(atlas.ambient.Frames) > 0 {
		g.welcomeFrame = atlas.ambient.Frames[g.waveIdx%len(atlas.ambient.Frames)]
	} else {
		g.welcomeFrame = "side_3q"
	}
	stepMs := atlas.ambient.StepMs
	if stepMs <= 0 {
		stepMs = 320
	}
	g.nextWelcomeAt = now.Add(time.Duration(stepMs) * time.Millisecond)
	minMs := atlas.idle.MinIntervalMs
	maxMs := atlas.idle.MaxIntervalMs
	if minMs <= 0 {
		minMs = 2800
	}
	if maxMs < minMs {
		maxMs = minMs + 2000
	}
	wait := minMs + g.rng.Intn(max(1, maxMs-minMs))
	g.nextIdleAt = now.Add(time.Duration(wait) * time.Millisecond)
}

func (g *girlStage) pickIdleSeq(atlas *girlAtlas) *girlIdleSeq {
	seqs := atlas.idle.Sequences
	if len(seqs) == 0 {
		return nil
	}
	total := 0
	for i := range seqs {
		w := seqs[i].Weight
		if w <= 0 {
			w = 1
		}
		total += w
	}
	r := g.rng.Intn(total)
	for i := range seqs {
		w := seqs[i].Weight
		if w <= 0 {
			w = 1
		}
		r -= w
		if r < 0 {
			return &seqs[i]
		}
	}
	return &seqs[0]
}

func (g *girlStage) tickWelcome(t *tab, now time.Time, atlas *girlAtlas, reduceMotion bool) bool {
	if g.welcomeTab != t || g.welcomeFrame == "" {
		g.resetWelcome(t, now, atlas)
		if reduceMotion {
			g.welcomeFrame = "side_3q"
			g.welcomePhase = "ambient"
			g.welcomeSlideCol = 0
		}
		return true
	}
	if reduceMotion {
		return false
	}
	changed := false
	// Smooth ease-out entrance glide-in over the first 280ms
	if g.welcomeSlideCol > 0 {
		elapsed := now.Sub(g.welcomeStartAt)
		const slideDur = 280 * time.Millisecond
		var nextSlide int
		if elapsed >= slideDur {
			nextSlide = 0
		} else {
			p := float64(elapsed) / float64(slideDur)
			inv := 1.0 - p
			nextSlide = int(6.0 * inv * inv)
		}
		if nextSlide != g.welcomeSlideCol {
			g.welcomeSlideCol = nextSlide
			changed = true
		}
	}
	switch g.welcomePhase {
	case "entrance":
		if !g.nextWelcomeAt.IsZero() && !now.Before(g.nextWelcomeAt) {
			g.entranceIdx++
			if g.entranceIdx < len(atlas.entrance) {
				step := atlas.entrance[g.entranceIdx]
				g.welcomeFrame = step.Frame
				changed = true
				if step.Ms > 0 && g.entranceIdx < len(atlas.entrance)-1 {
					g.nextWelcomeAt = now.Add(time.Duration(step.Ms) * time.Millisecond)
				} else {
					g.enterAmbient(now, atlas)
				}
			} else {
				g.enterAmbient(now, atlas)
				changed = true
			}
		}
	case "ambient":
		// Sync idle blink/actions strictly to waveIdx == 0 so hair breeze NEVER snaps phase!
		if g.waveIdx == 0 && !g.nextIdleAt.IsZero() && !now.Before(g.nextIdleAt) {
			if seq := g.pickIdleSeq(atlas); seq != nil && len(seq.Steps) > 0 {
				g.welcomePhase = "idle_action"
				g.idleSeq = seq
				g.idleStepIdx = 0
				g.welcomeFrame = seq.Steps[0].Frame
				ms := seq.Steps[0].Ms
				if ms > 0 && len(seq.Steps) > 1 {
					g.nextWelcomeAt = now.Add(time.Duration(ms) * time.Millisecond)
				} else {
					g.enterAmbient(now, atlas)
				}
				return true
			}
		}
		if !g.nextWelcomeAt.IsZero() && !now.Before(g.nextWelcomeAt) && len(atlas.ambient.Frames) > 0 {
			g.waveIdx = (g.waveIdx + 1) % len(atlas.ambient.Frames)
			g.welcomeFrame = atlas.ambient.Frames[g.waveIdx]
			stepMs := atlas.ambient.StepMs
			if stepMs <= 0 {
				stepMs = 220
			}
			g.nextWelcomeAt = now.Add(time.Duration(stepMs) * time.Millisecond)
			changed = true
		}
	case "idle_action":
		if !g.nextWelcomeAt.IsZero() && !now.Before(g.nextWelcomeAt) {
			g.idleStepIdx++
			if g.idleSeq != nil && g.idleStepIdx < len(g.idleSeq.Steps) {
				step := g.idleSeq.Steps[g.idleStepIdx]
				g.welcomeFrame = step.Frame
				changed = true
				if step.Ms > 0 && g.idleStepIdx < len(g.idleSeq.Steps)-1 {
					g.nextWelcomeAt = now.Add(time.Duration(step.Ms) * time.Millisecond)
				} else {
					g.enterAmbient(now, atlas)
				}
			} else {
				g.enterAmbient(now, atlas)
				changed = true
			}
		}
	}
	return changed
}

func (g *girlStage) pickPetAutonomous(paneW, petW int) {
	g.petStateTick = 0
	r := g.rng.Float64()
	if g.petActivity == "yawn" {
		// Cute yawn naturally leads into a cozy nap!
		g.petActivity = "sleep"
		g.petStateDur = 28 + g.rng.Intn(26)
		return
	}
	if g.petIdleTicks > 75 && r < 0.48 {
		g.petActivity = "yawn"
		g.petStateDur = 6
		return
	}
	minX := 2
	maxX := max(minX+2, paneW-petW-2)
	switch {
	case r < 0.42:
		g.petActivity = "walk"
		if g.petX <= minX+6 {
			g.petFacing = 1
		} else if g.petX >= maxX-6 {
			g.petFacing = -1
		} else if g.rng.Float64() < 0.5 {
			g.petFacing = -1
		} else {
			g.petFacing = 1
		}
		g.petStateDur = 14 + g.rng.Intn(26)
	case r < 0.68:
		g.petActivity = "read"
		g.petStateDur = 20 + g.rng.Intn(22)
	case r < 0.80:
		g.petActivity = "wave"
		g.petStateDur = 10
	case r < 0.92:
		g.petActivity = "idle"
		g.petStateDur = 10 + g.rng.Intn(14)
	default:
		g.petActivity = "jump"
		g.petStateDur = 6
	}
}

func (g *girlStage) syncPetSession(t *tab, paneW, petW int) {
	if t == nil {
		return
	}
	subWorking, subWaiting := tabSubsState(t)
	waiting := t.waiting || t.asking || t.stateWaiting || subWaiting
	working := t.busy || t.working || subWorking
	typing := t.draft

	next := "idle"
	switch {
	case waiting:
		next = "waiting"
	case working:
		next = "working"
	case g.petPrevBusy:
		next = "done"
	case typing:
		next = "typing"
	}
	g.petPrevBusy = working

	prev := g.petSession
	g.petSession = next
	if next == "typing" {
		g.petIdleTicks = 0
		if prev != "typing" {
			g.petTargetX = min(max(4, paneW/5), max(4, paneW-petW-4))
		}
	} else if next == "done" && prev != "done" {
		g.petCelebrate = 10
		g.petIdleTicks = 0
		g.petActivity = "jump"
		g.petStateTick = 0
	} else if next == "working" || next == "waiting" {
		g.petIdleTicks = 0
	}
}

func (g *girlStage) tickPet(t *tab, now time.Time, paneW, petW int, reduceMotion bool) bool {
	if g.nextPetAt.IsZero() {
		g.petX = max(2, (paneW-petW)*2/3)
		g.nextPetAt = now.Add(165 * time.Millisecond)
		return true
	}
	if reduceMotion {
		g.petActivity = "read"
		return false
	}
	if now.Before(g.nextPetAt) {
		return false
	}
	g.nextPetAt = now.Add(165 * time.Millisecond)
	g.syncPetSession(t, paneW, petW)

	g.petTick++
	g.petStateTick++
	minX := 2
	maxX := max(minX, paneW-petW-2)
	if g.petX > maxX {
		g.petX = maxX
	}

	if g.petCelebrate > 0 {
		g.petCelebrate--
		switch g.petCelebrate % 3 {
		case 2:
			g.petActivity = "jump"
		case 1:
			g.petActivity = "dance"
		default:
			g.petActivity = "idle"
		}
		if g.petCelebrate == 0 && g.petSession == "done" {
			g.petSession = "idle"
			g.pickPetAutonomous(paneW, petW)
		}
		return true
	}
	if g.petSession == "waiting" {
		g.petActivity = "alert"
		return true
	}
	if g.petSession == "working" {
		g.petActivity = "busy"
		if g.petTick%3 == 0 {
			g.petX += g.petFacing
			if g.petX <= minX {
				g.petX = minX
				g.petFacing = 1
			} else if g.petX >= maxX {
				g.petX = maxX
				g.petFacing = -1
			}
		}
		return true
	}
	if g.petSession == "typing" {
		target := g.petTargetX
		if target < minX {
			target = minX + 4
		}
		if g.petX < target-2 {
			g.petActivity = "walk"
			g.petFacing = 1
			g.petX = min(maxX, g.petX+2)
		} else if g.petX > target+2 {
			g.petActivity = "walk"
			g.petFacing = -1
			g.petX = max(minX, g.petX-2)
		} else {
			g.petActivity = "peek"
			g.petFacing = 1
		}
		return true
	}

	g.petIdleTicks++
	if g.petActivity == "walk" {
		g.petX += g.petFacing
		if g.petX <= minX {
			g.petX = minX
			g.petFacing = 1
			if g.rng.Float64() < 0.45 {
				g.pickPetAutonomous(paneW, petW)
			}
		} else if g.petX >= maxX {
			g.petX = maxX
			g.petFacing = -1
			if g.rng.Float64() < 0.45 {
				g.pickPetAutonomous(paneW, petW)
			}
		}
	}
	if g.petStateTick >= g.petStateDur {
		g.pickPetAutonomous(paneW, petW)
	}
	return true
}

func (g *girlStage) petSpriteName() string {
	t := g.petTick
	switch g.petActivity {
	case "walk":
		frames := [4]string{"walk1", "walk2", "walk3", "walk4"}
		return frames[t%4]
	case "read":
		frames := [3]string{"read1", "read2", "read3"}
		return frames[(t/5)%3]
	case "sleep":
		if (t/4)%2 == 0 {
			return "sleep1"
		}
		return "sleep2"
	case "yawn":
		return "yawn"
	case "wave":
		if (t/2)%2 == 0 {
			return "wave1"
		}
		return "wave2"
	case "dance":
		return "dance"
	case "jump":
		if t%2 == 0 {
			return "jump"
		}
		return "idle"
	case "peek":
		return "peek"
	case "alert":
		if t%3 == 0 {
			return "jump"
		}
		return "alert"
	case "busy":
		if (t/2)%2 == 0 {
			return "busy1"
		}
		return "busy2"
	default:
		if t%17 == 0 {
			return "blink"
		}
		return "idle"
	}
}

func pickGoGirlTier(atlas *girlAtlas, availW, availH int) string {
	order := []string{"xl", "lg", "md", "sm"}
	for _, id := range order {
		td, ok := atlas.tiers[id]
		if !ok {
			continue
		}
		if td.rows <= availH && td.cols+6 <= availW {
			return id
		}
	}
	return ""
}

// girlLayer represents one frame's composited transparent sprite layer.
type girlLayer struct {
	top    int
	left   int
	sprite *girlSprite
}

func (l *girlLayer) apply(y int, base string, totalW int) string {
	if l == nil || l.sprite == nil {
		return base
	}
	r := y - l.top
	if r < 0 || r >= l.sprite.rows {
		return base
	}
	return compositeTransparentRuns(base, l.left, l.sprite.lines[r], totalW)
}

func (a *app) pollGirlChannel() {
	t := a.active
	if t == nil || t.channel == "" {
		return
	}
	path := t.channel + ".girl"
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = os.Remove(path)
	cmd := strings.ToLower(strings.TrimSpace(string(b)))
	if cmd == "" {
		return
	}
	a.girl.ensureInit()
	switch cmd {
	case "replay":
		atlas := loadGirlAtlas()
		if atlas.loadErr == nil {
			a.girl.resetWelcome(t, time.Now(), atlas)
			t.girlChatted = false
			a.dirty = true
		}
	default:
		a.girl.mode = normalizeGirlMode(cmd)
		if a.girl.mode == girlModeWelcome {
			t.girlChatted = false
		}
		a.dirty = true
	}
}

// canRenderGirl reports whether the current pane is in a clean state where
// compositing a transparent sprite will never interfere with scrolling, text
// selection, search, settings, or alt-screen TUI apps.
func (a *app) canRenderGirl(t *tab, subview bool) bool {
	a.girl.ensureInit()
	if a.girl.mode == girlModeOff {
		return false
	}
	if t == nil || t.vt == nil || !t.painted || subview {
		return false
	}
	if t.vt.IsAltScreen() || t.scroll > 0 || a.page != nil || a.find != nil || a.shown != nil || a.sel.visible() {
		return false
	}
	return true
}

func (a *app) tickGirl(now time.Time, subview bool) {
	t := a.active
	if !a.canRenderGirl(t, subview) {
		a.girl.clearHit()
		return
	}
	atlas := loadGirlAtlas()
	if atlas.loadErr != nil {
		return
	}
	// Mark a tab as having chatted once it becomes busy, has scrollback, or receives messages.
	if t.busy || t.working || t.vt.ScrollbackLen() > 0 || t.stateMessage {
		t.girlChatted = true
	}
	reduceMotion := subMotionMode(a.settings.appearance.Motion) == "off"
	wantWelcome := a.girl.mode == girlModeWelcome || (a.girl.mode == girlModeAuto && !t.girlChatted)
	// If auto mode fell back to the chibi pet (e.g. compact terminal height), tick the pet!
	if wantWelcome && a.girl.activeKind != "pet" {
		if a.girl.tickWelcome(t, now, atlas, reduceMotion) {
			a.dirty = true
		}
		return
	}
	// Pause mini-mode movement while hovered so her hitbox stays steady until
	// the pointer leaves (including during native Shift+Drag selection).
	if a.girl.hoverHidden {
		return
	}
	if a.girl.tickPet(t, now, a.w, atlas.petW, reduceMotion) {
		a.dirty = true
	}
}

// updateGirlHover temporarily hides mini-mode Shiori whenever the pointer moves
// over or right beside her so obscured terminal text is immediately readable
// and selectable without toggling /shiori off.
func (a *app) updateGirlHover(p pointer) {
	g := &a.girl
	if g.hitTab == nil || g.hitTab != a.active || g.activeKind != "pet" || g.hitCols <= 0 || g.hitRows <= 0 {
		a.clearGirlHover()
		return
	}
	paneX := p.x - 1 - a.panelOffset()
	paneY := a.paneY(p.y)
	hit := !a.onBar(p.y) && p.x > a.panelOffset() &&
		paneX >= g.hitLeft-2 && paneX < g.hitLeft+g.hitCols+2 &&
		paneY >= g.hitTop-1 && paneY < g.hitTop+g.hitRows+1
	if g.hoverHidden != hit {
		g.hoverHidden = hit
		a.dirty = true
	}
}

func (a *app) clearGirlHover() {
	if a.girl.hoverHidden {
		a.girl.hoverHidden = false
		a.dirty = true
	}
}

// restoreGirlUnderneath puts the clean pre-sprite pane rows back into a freshly
// captured selection snapshot so dragging across Shiori always copies pure text.
func (a *app) restoreGirlUnderneath(t *tab, dst []string) {
	if a.girl.paintedTab != t || len(a.girl.underRows) == 0 {
		return
	}
	for i, raw := range a.girl.underRows {
		y := a.girl.underTop + i
		if y >= 0 && y < len(dst) {
			dst[y] = raw
		}
	}
}

var girlLogoWide = []string{
	" ██████╗ ███╗   ███╗██████╗       ████████╗ █████╗ ██████╗ ███████╗",
	"██╔═══██╗████╗ ████║██╔══██╗      ╚══██╔══╝██╔══██╗██╔══██╗██╔════╝",
	"██║   ██║██╔████╔██║██████╔╝█████╗   ██║   ███████║██████╔╝███████╗",
	"██║   ██║██║╚██╔╝██║██╔═══╝ ╚════╝   ██║   ██╔══██║██╔══██╗╚════██║",
	"╚██████╔╝██║ ╚═╝ ██║██║              ██║   ██║  ██║██████╔╝███████║",
	" ╚═════╝ ╚═╝     ╚═╝╚═╝              ╚═╝   ╚═╝  ╚═╝╚═════╝ ╚══════╝",
}

var girlLogoCompact = []string{
	" ██████╗ ███╗   ███╗██████╗ ",
	"██╔═══██╗████╗ ████║██╔══██╗",
	"██║   ██║██╔████╔██║██████╔╝",
	"██║   ██║██║╚██╔╝██║██╔═══╝ ",
	"╚██████╔╝██║ ╚═╝ ██║██║     ",
	" ╚═════╝ ╚═╝     ╚═╝╚═╝     ",
	" ████████╗ █████╗ ██████╗ ███████╗",
	" ╚══██╔══╝██╔══██╗██╔══██╗██╔════╝",
	"    ██║   ███████║██████╔╝███████╗",
	"    ██║   ██╔══██║██╔══██╗╚════██║",
	"    ██║   ██║  ██║██████╔╝███████║",
	"    ╚═╝   ╚═╝  ╚═╝╚═════╝ ╚══════╝",
}

var girlLogoGrad = [6][3]uint8{
	{245, 214, 130},
	{240, 202, 122},
	{234, 214, 170},
	{210, 210, 180},
	{164, 188, 146},
	{116, 156, 110},
}

func colorGirlLogoLine(line string, row int) string {
	c := girlLogoGrad[row%len(girlLogoGrad)]
	sr := uint8(float64(c[0]) * 0.58)
	sg := uint8(float64(c[1]) * 0.56)
	sbCol := uint8(float64(c[2]) * 0.54)
	var b strings.Builder
	for _, r := range line {
		switch r {
		case ' ':
			b.WriteByte(' ')
		case '╔', '╗', '╚', '╝', '═', '║':
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm%c", sr, sg, sbCol, r)
		default:
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%dm%c", c[0], c[1], c[2], r)
		}
	}
	b.WriteString("\x1b[39m")
	return b.String()
}

// extractWelcomeInfoLines pulls useful live startup notes (MCP servers, default
// model, tip) from OMP's inline startup block so nothing is lost when rendering
// the full Welcome stage.
func extractWelcomeInfoLines(startup []string) []string {
	var info []string
	for _, raw := range startup {
		plain := strings.TrimSpace(ansi.Strip(raw))
		if plain == "" {
			continue
		}
		if strings.HasPrefix(plain, "Connected to MCP") ||
			strings.HasPrefix(plain, "Default model:") ||
			strings.HasPrefix(plain, "Tip:") {
			info = append(info, plain)
		}
	}
	return info
}

func paintWelcomeLeftPanel(paneLines []string, stageH, artLeft int, info []string) {
	leftAreaW := artLeft - 4
	if leftAreaW < 26 || stageH < 10 {
		return
	}
	leftPad := max(3, leftAreaW/10)
	usableW := leftAreaW - leftPad
	if usableW < 22 {
		return
	}
	var logo []string
	if usableW >= 68 {
		logo = girlLogoWide
	} else if usableW >= 36 {
		logo = girlLogoCompact
	}

	type infoRow struct {
		color string
		text  string
	}
	rows := []infoRow{
		{color: "238;226;206", text: "Multi-tab AI Workspace · Terminal Orchestrator"},
	}
	if len(info) > 0 {
		for _, s := range info {
			if len(rows) >= 4 {
				break
			}
			col := "150;178;132"
			if strings.HasPrefix(s, "Tip:") {
				col = "136;150;172"
			}
			rows = append(rows, infoRow{color: col, text: s})
		}
	} else {
		rows = append(rows,
			infoRow{color: "150;178;132", text: "Tabs  ·  Memory  ·  Subsessions  ·  Themes"},
			infoRow{color: "136;150;172", text: "Tips: /shiori mini 切迷你形态  ·  Alt+T 新建标签"},
		)
	}

	blockH := len(logo) + len(rows)*2
	if len(logo) > 0 {
		blockH += 3
	}
	ry := max(1, (stageH-blockH)*42/100)
	padStr := strings.Repeat(" ", leftPad)
	for i, l := range logo {
		if ry >= stageH {
			break
		}
		paneLines[ry] = padStr + colorGirlLogoLine(l, i)
		ry++
	}
	if len(logo) > 0 && ry+1 < stageH {
		ry++
		barW := min(usableW, 46)
		bar := "━━━ ✦ " + strings.Repeat("━", max(4, barW-10)) + " ✦ ━━━"
		paneLines[ry] = padStr + "\x1b[38;2;182;66;80m" + bar + "\x1b[39m"
		ry += 2
	}
	for _, item := range rows {
		if ry >= stageH {
			break
		}
		txt := cutWidth(item.text, usableW, "…")
		paneLines[ry] = padStr + "\x1b[38;2;" + item.color + "m" + txt + "\x1b[39m"
		ry += 2
	}
}

// buildGirlLayer computes the transparent sprite overlay for the current frame.
// The Prompt editor is already anchored to the bottom of the live viewport by
// dockLayout.pinEditorToBottom; on empty fresh tabs in welcome/auto mode, this
// renders the Welcome stage (left OMP-TABS banner + live startup info, right
// animated bookworm girl) directly above editorTopY.
func (a *app) buildGirlLayer(t *tab, paneLines []string, subview bool) *girlLayer {
	a.girl.paintedTab = nil
	a.girl.underRows = a.girl.underRows[:0]
	if !a.canRenderGirl(t, subview) || len(paneLines) == 0 {
		a.girl.clearHit()
		return nil
	}
	atlas := loadGirlAtlas()
	if atlas.loadErr != nil {
		a.girl.clearHit()
		return nil
	}
	editorTopY, footerY := detectEditorBounds(paneLines, a.w)
	if editorTopY < 0 {
		a.girl.clearHit()
		return nil
	}

	if t.busy || t.working || t.vt.ScrollbackLen() > 0 || t.stateMessage {
		t.girlChatted = true
	}
	useWelcome := a.girl.mode == girlModeWelcome || (a.girl.mode == girlModeAuto && !t.girlChatted)

	if useWelcome && footerY >= editorTopY {
		frameID := a.girl.welcomeFrame
		if frameID == "" {
			frameID = "side_3q"
		}
		// Fit portrait above the bottom-pinned Prompt editor (never clip ahoge!).
		if editorTopY >= 24 {
			if tierID := pickGoGirlTier(atlas, a.w, editorTopY); tierID != "" {
				if sp := atlas.portraitSprite(tierID, frameID); sp != nil {
					startupInfo := extractWelcomeInfoLines(paneLines[:editorTopY])
					a.girl.paintedTab = t
					a.girl.underTop = 0
					a.girl.underRows = append(a.girl.underRows[:0], paneLines[:editorTopY]...)
					a.girl.clearHit()

					// Clear only the upper welcome canvas above the already-pinned editor.
					for y := 0; y < editorTopY; y++ {
						paneLines[y] = ""
					}

					rightMargin := max(2, a.w/25)
					left := max(0, a.w-sp.cols-rightMargin)
					top := max(0, editorTopY-sp.rows)
					paintWelcomeLeftPanel(paneLines, editorTopY, left, startupInfo)

					a.girl.activeKind = "welcome"
					return &girlLayer{top: top, left: left + a.girl.welcomeSlideCol, sprite: sp}
				}
			}
		}
		if a.girl.mode == girlModeWelcome {
			a.girl.activeKind = "welcome"
			a.girl.clearHit()
			return nil
		}
	}

	// Mini 16x7 Shiori standing flush on editorTopY!
	if editorTopY < atlas.petRows {
		a.girl.clearHit()
		return nil
	}
	a.girl.activeKind = "pet"
	name := a.girl.petSpriteName()
	var sp *girlSprite
	if a.girl.petFacing < 0 {
		sp = atlas.petLeft[name]
	} else {
		sp = atlas.petRight[name]
	}
	if sp == nil {
		sp = atlas.petRight["idle"]
	}
	if sp == nil {
		a.girl.clearHit()
		return nil
	}
	left := max(2, min(a.girl.petX, max(2, a.w-sp.cols-2)))
	top := editorTopY - sp.rows
	a.girl.hitTab = t
	a.girl.hitLeft = left
	a.girl.hitTop = top
	a.girl.hitCols = sp.cols
	a.girl.hitRows = sp.rows
	if a.girl.hoverHidden {
		return nil
	}
	end := min(len(paneLines), top+sp.rows)
	a.girl.paintedTab = t
	a.girl.underTop = top
	a.girl.underRows = append(a.girl.underRows[:0], paneLines[top:end]...)
	return &girlLayer{top: top, left: left, sprite: sp}
}

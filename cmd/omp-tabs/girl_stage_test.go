package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestGirlAtlasEmbedsDecodeCleanly(t *testing.T) {
	atlas := loadGirlAtlas()
	if atlas.loadErr != nil {
		t.Fatalf("loadGirlAtlas failed: %v", atlas.loadErr)
	}
	for _, tier := range []string{"sm", "md", "lg", "xl"} {
		sp := atlas.portraitSprite(tier, "side_3q")
		if sp == nil || sp.cols <= 0 || sp.rows <= 0 {
			t.Fatalf("tier %s missing side_3q sprite", tier)
		}
		w0 := atlas.portraitSprite(tier, "side_3q_wave0")
		w3 := atlas.portraitSprite(tier, "side_3q_wave3")
		if w0 == nil || w3 == nil {
			t.Fatalf("tier %s missing wave frames", tier)
		}
	}
	if atlas.petW != 16 || atlas.petRows != 7 {
		t.Fatalf("unexpected pet geometry: %dx%d", atlas.petW, atlas.petRows)
	}
	for _, name := range []string{"idle", "walk1", "walk2", "read1", "sleep1", "jump", "peek", "alert", "busy1"} {
		if atlas.petRight[name] == nil || atlas.petLeft[name] == nil {
			t.Fatalf("missing pet sprite %q", name)
		}
	}
}

func TestCompositeTransparentRunsPreservesUncoveredText(t *testing.T) {
	base := "LEFT-CHAT-TEXT      MIDDLE      RIGHT-CHAT-TEXT"
	runs := []girlSpan{
		{start: 2, width: 3, ansi: "\x1b[38;2;255;0;0m███\x1b[39;49m"},
		{start: 14, width: 2, ansi: "\x1b[38;2;0;255;0m▀▄\x1b[39;49m"},
	}
	out := compositeTransparentRuns(base, 14, runs, len(base))
	plain := ansi.Strip(out)
	if !strings.HasPrefix(plain, "LEFT-CHAT-TEXT") {
		t.Fatalf("left text clobbered: %q", plain)
	}
	if !strings.Contains(plain, "███") || !strings.Contains(plain, "▀▄") {
		t.Fatalf("sprite spans missing: %q", plain)
	}
	if !strings.Contains(plain, "MIDDLE") {
		t.Fatalf("interior transparent gap text clobbered: %q", plain)
	}
	if !strings.HasSuffix(plain, "RIGHT-CHAT-TEXT") {
		t.Fatalf("right text clobbered: %q", plain)
	}
}

func TestDetectEditorTopRowHandlesSingleAndMultiLineEditors(t *testing.T) {
	w := 100
	rule := strings.Repeat("─", w)
	single := make([]string, 40)
	single[36] = strings.Repeat("─", 50) + " DeepSeek V4.1 Flash " + strings.Repeat("─", 29)
	single[37] = "> "
	single[38] = rule
	single[39] = " D:\\repo  main"
	if got := detectEditorTopRow(single, w); got != 36 {
		t.Fatalf("single-line editorTopRow = %d, want 36", got)
	}

	multi := make([]string, 40)
	multi[33] = strings.Repeat("─", 50) + " DeepSeek V4.1 Flash " + strings.Repeat("─", 29)
	multi[34] = "> line 1"
	multi[35] = "  line 2"
	multi[36] = "  line 3"
	multi[37] = "  line 4"
	multi[38] = rule
	multi[39] = " D:\\repo  main"
	if got := detectEditorTopRow(multi, w); got != 33 {
		t.Fatalf("multi-line editorTopRow = %d, want 33", got)
	}

	// Short inline session (rows 0..17 populated, rows 18..44 blank)
	shortInline := make([]string, 45)
	shortInline[1] = "        omp v19.9.2"
	shortInline[14] = strings.Repeat("─", 50) + " DeepSeek V4.1 Flash " + strings.Repeat("─", 29)
	shortInline[15] = "> What's in this project?"
	shortInline[16] = rule
	shortInline[17] = " D:\\Home\\pengyou  max"
	if got := detectEditorTopRow(shortInline, w); got != 14 {
		t.Fatalf("short inline editorTopRow = %d, want 14", got)
	}
}

func TestGirlStageAutoTransitionsFromWelcomeToChibiPet(t *testing.T) {
	a := &app{w: 180, h: 40, girl: newGirlStage(girlModeAuto)}
	tab := &tab{vt: cvt.NewEmulator(180, 40), painted: true}
	a.active = tab

	// Simulate fresh short inline OMP startup (editor at rows 10..13, rest blank!)
	pane := make([]string, 40)
	pane[1] = strings.Repeat(" ", 78) + "omp v19.9.2"
	pane[6] = "Connected to MCP servers: browse, cairn"
	pane[10] = strings.Repeat("─", 180)
	pane[11] = "> "
	pane[12] = strings.Repeat("─", 180)
	pane[13] = " D:\\Home\\Cloud  max"

	// 1. Fresh empty tab -> pins real Prompt editor to bottom (rows 36..39), renders
	//    left OMP-TABS welcome banner + right 34-row animated girl directly above it!
	a.tickGirl(time.Now(), false)
	layer := a.buildGirlLayer(tab, pane, false)
	if layer == nil || layer.sprite == nil {
		t.Fatal("expected welcome portrait on fresh empty tab")
	}
	if layer.sprite.rows != 34 {
		t.Fatalf("expected lg 34-row tier above bottom-pinned editor (36 rows), got %d rows", layer.sprite.rows)
	}
	if layer.top != 36-34 {
		t.Fatalf("portrait should stand flush on bottom-pinned editorTop=36 (top=2), got top=%d", layer.top)
	}
	if a.girl.editorShift != 26 || a.girl.editorSrcTop != 10 {
		t.Fatalf("expected editor shifted down by 26 from row 10, got shift=%d srcTop=%d", a.girl.editorShift, a.girl.editorSrcTop)
	}
	if !strings.Contains(ansi.Strip(pane[37]), "> ") {
		t.Fatalf("expected real Prompt line pinned at row 37, got %q", ansi.Strip(pane[37]))
	}
	if !strings.Contains(ansi.Strip(strings.Join(pane[:36], "\n")), "Connected to MCP servers") {
		t.Fatal("expected live MCP startup info preserved in left welcome panel")
	}

	// 2. Once tab becomes busy / chatted -> switches seamlessly to 16x7 chibi rooftop pet!
	pane2 := make([]string, 40)
	pane2[10] = strings.Repeat("─", 180)
	pane2[11] = "> hello"
	pane2[12] = strings.Repeat("─", 180)
	pane2[13] = " D:\\Home\\Cloud  max"
	tab.working = true
	a.tickGirl(time.Now().Add(300*time.Millisecond), false)
	if !tab.girlChatted {
		t.Fatal("expected tab.girlChatted = true once working")
	}
	petLayer := a.buildGirlLayer(tab, pane2, false)
	if petLayer == nil || petLayer.sprite == nil {
		t.Fatal("expected mini chibi pet layer after tab chatted")
	}
	if a.girl.editorShift != 0 {
		t.Fatalf("expected zero editor shift in pet mode, got %d", a.girl.editorShift)
	}
	if petLayer.sprite.cols != 16 || petLayer.sprite.rows != 7 {
		t.Fatalf("expected 16x7 chibi pet, got %dx%d", petLayer.sprite.cols, petLayer.sprite.rows)
	}
	if petLayer.top != 10-7 {
		t.Fatalf("pet feet should stand flush on editorTop=10 (top=3), got top=%d", petLayer.top)
	}

	// 3. Scrollback or off mode hides cleanly
	tab.scroll = 3
	if a.buildGirlLayer(tab, pane2, false) != nil {
		t.Fatal("expected girl layer hidden while scrolled into history")
	}
	tab.scroll = 0
	a.girl.mode = girlModeOff
	if a.buildGirlLayer(tab, pane2, false) != nil {
		t.Fatal("expected girl layer hidden in off mode")
	}
}

func TestPollGirlChannelSwitchesModes(t *testing.T) {
	dir := t.TempDir()
	ch := filepath.Join(dir, "tab1")
	tab := &tab{channel: ch, girlChatted: true}
	a := &app{active: tab, girl: newGirlStage(girlModeAuto)}

	if err := os.WriteFile(ch+".girl", []byte("pet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.pollGirlChannel()
	if a.girl.mode != girlModePet || !a.dirty {
		t.Fatalf("got mode=%q dirty=%v, want pet/true", a.girl.mode, a.dirty)
	}
	if _, err := os.Stat(ch + ".girl"); !os.IsNotExist(err) {
		t.Fatal("expected .girl signal file to be removed after read")
	}
}

func TestGirlStageYieldsToLoadHintAndPreservesScrollBarWidths(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	w, h := 140, 40
	vt := cvt.NewEmulator(w, h)
	rule := strings.Repeat("─", w)
	_, _ = vt.Write([]byte("\x1b[2;1Homp v19.9.2\x1b[11;1H" + rule + "\x1b[12;1H> \x1b[13;1H" + rule + "\x1b[14;1H D:\\repo"))

	// 1. While loadHint is active (started recently, not yet ready), girl stage yields so
	//    the restore hint on row 1 is never overwritten.
	tb := &tab{vt: vt, painted: true, started: time.Now(), ready: false, label: label{number: 1, name: "One"}}
	a := &app{w: w, h: h, total: w, fullH: h + 1, active: tb, tabs: []*tab{tb}, dirty: true, girl: newGirlStage(girlModeAuto)}
	a.settings, _ = parseSettings(nil)
	_ = capturePaint(t, a)
	if !strings.Contains(ansi.Strip(a.frames[1]), "正在恢复会话") {
		t.Fatalf("expected restore hint preserved on row 1, got %q", ansi.Strip(a.frames[1]))
	}
	if a.girl.editorShift != 0 {
		t.Fatalf("expected no welcome editorShift while loadHint active, got %d", a.girl.editorShift)
	}

	// 2. Once ready, welcome stage renders cleanly alongside a visible scrollbar without
	//    corrupting row widths.
	tb.ready = true
	a.scrollCols = 2
	a.total = w + a.scrollCols
	a.settings.scrolling.bar = "on"
	a.dirty = true
	_ = capturePaint(t, a)
	if a.girl.editorShift <= 0 {
		t.Fatalf("expected welcome stage to bottom-pin editor once ready, got shift=%d", a.girl.editorShift)
	}
	if !strings.Contains(ansi.Strip(a.frames[h-3]), "> ") {
		t.Fatalf("expected bottom-pinned prompt row at h-3, got %q", ansi.Strip(a.frames[h-3]))
	}
}

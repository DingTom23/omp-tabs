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

	// Simulate fresh short inline OMP startup whose Prompt editor has already been
	// bottom-pinned by dockLayout.pinEditorToBottom (rows 36..39).
	pane := make([]string, 40)
	pane[1] = strings.Repeat(" ", 78) + "omp v19.9.2"
	pane[6] = "Connected to MCP servers: browse, cairn"
	pane[36] = strings.Repeat("─", 180)
	pane[37] = "> "
	pane[38] = strings.Repeat("─", 180)
	pane[39] = " D:\\Home\\Cloud  max"

	// 1. Fresh empty tab -> renders left OMP-TABS welcome banner + right 34-row
	//    animated girl directly above the bottom-pinned Prompt editor!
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
	if !strings.Contains(ansi.Strip(pane[37]), "> ") {
		t.Fatalf("expected real Prompt line preserved at row 37, got %q", ansi.Strip(pane[37]))
	}
	if !strings.Contains(ansi.Strip(strings.Join(pane[:36], "\n")), "Connected to MCP servers") {
		t.Fatal("expected live MCP startup info preserved in left welcome panel")
	}

	// 2. Once tab becomes busy / chatted -> switches seamlessly to 16x7 chibi rooftop pet!
	pane2 := make([]string, 40)
	pane2[36] = strings.Repeat("─", 180)
	pane2[37] = "> hello"
	pane2[38] = strings.Repeat("─", 180)
	pane2[39] = " D:\\Home\\Cloud  max"
	tab.working = true
	a.tickGirl(time.Now().Add(300*time.Millisecond), false)
	if !tab.girlChatted {
		t.Fatal("expected tab.girlChatted = true once working")
	}
	petLayer := a.buildGirlLayer(tab, pane2, false)
	if petLayer == nil || petLayer.sprite == nil {
		t.Fatal("expected mini chibi pet layer after tab chatted")
	}
	if petLayer.sprite.cols != 16 || petLayer.sprite.rows != 7 {
		t.Fatalf("expected 16x7 chibi pet, got %dx%d", petLayer.sprite.cols, petLayer.sprite.rows)
	}
	if petLayer.top != 36-7 {
		t.Fatalf("pet feet should stand flush on bottom-pinned editorTop=36 (top=29), got top=%d", petLayer.top)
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

	if err := os.WriteFile(ch+".girl", []byte("mini\n"), 0o600); err != nil {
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
	if tb.dock.pinShift != 0 {
		t.Fatalf("expected no bottom-pin shift while loadHint active, got %d", tb.dock.pinShift)
	}

	// 2. Once ready, editor pins natively to bottom and welcome stage renders cleanly
	//    alongside a visible scrollbar without corrupting row widths.
	tb.ready = true
	a.scrollCols = 2
	a.total = w + a.scrollCols
	a.settings.scrolling.bar = "on"
	a.dirty = true
	_ = capturePaint(t, a)
	if tb.dock.pinShift <= 0 {
		t.Fatalf("expected dock to bottom-pin editor once ready, got pinShift=%d", tb.dock.pinShift)
	}
	if !strings.Contains(ansi.Strip(a.frames[h-3]), "> ") {
		t.Fatalf("expected bottom-pinned prompt row at h-3, got %q", ansi.Strip(a.frames[h-3]))
	}
}

func TestShioriHoverDodgeAndSelectionCopiesPureText(t *testing.T) {
	w, h := 120, 36
	vt := cvt.NewEmulator(w, h)
	rule := strings.Repeat("─", w)
	// Place real terminal text directly across rows 25..31 where mini Shiori (rows 25..31) stands.
	var seq strings.Builder
	for r := 1; r <= 32; r++ {
		seq.WriteString(strings.Repeat(" ", 0))
		if r == 28 {
			seq.WriteString("\x1b[28;1Hconst SECRET_TOKEN = \"pure-underlying-code-line-1234567890-abcdefg\";")
		} else {
			seq.WriteString("\x1b[" + string(rune('0'+r/10)) + string(rune('0'+r%10)) + ";1Hline")
		}
	}
	seq.WriteString("\x1b[33;1H" + rule + "\x1b[34;1H> \x1b[35;1H" + rule + "\x1b[36;1H D:\\repo")
	_, _ = vt.Write([]byte(seq.String()))

	tb := &tab{vt: vt, painted: true, ready: true, girlChatted: true, label: label{number: 1, name: "One"}}
	a := &app{w: w, h: h, total: w, fullH: h + 1, active: tb, tabs: []*tab{tb}, dirty: true, girl: newGirlStage(girlModePet)}
	a.girl.petX = 12 // directly over SECRET_TOKEN on row 27 (0-indexed)
	a.settings, _ = parseSettings(nil)

	// 1. Initial paint: Shiori is composited over row 27 (so a.frames[27] contains sprite blocks).
	_ = capturePaint(t, a)
	if !strings.ContainsAny(ansi.Strip(a.frames[27]), "▀▄█") {
		t.Fatalf("expected mini Shiori composited on row 27, got %q", ansi.Strip(a.frames[27]))
	}

	// 2. Drag-select starting from row 27 (while Shiori was visible): selection MUST restore
	//    100% pure underlying text with zero sprite blocks!
	a.pointer(pointer{code: 0, x: 1, y: a.screenY(27)})
	a.pointer(pointer{code: 32, x: 70, y: a.screenY(27)})
	if a.sel == nil || !a.sel.visible() {
		t.Fatal("expected selection active")
	}
	copied := a.sel.text(a.w)
	if !strings.Contains(copied, `const SECRET_TOKEN = "pure-underlying-code-line-1234567890-abcdefg";`) {
		t.Fatalf("selection text corrupted by Shiori: %q", copied)
	}
	if strings.ContainsAny(copied, "▀▄█") {
		t.Fatalf("selection leaked sprite blocks into copied text: %q", copied)
	}
	a.deselect()
	a.dirty = true
	_ = capturePaint(t, a)

	// 3. Hovering mouse near Shiori's hitbox automatically hides her so text behind her is
	//    immediately unobstructed (works for reading AND native Shift+Drag copy).
	a.pointer(pointer{code: 35, x: a.girl.hitLeft + 4, y: a.screenY(27)})
	if !a.girl.hoverHidden {
		t.Fatal("expected Shiori to hide when pointer hovers over her hitbox")
	}
	_ = capturePaint(t, a)
	if strings.ContainsAny(ansi.Strip(a.frames[27]), "▀▄█") {
		t.Fatalf("expected row 27 completely unobstructed while hovered, got %q", ansi.Strip(a.frames[27]))
	}
	if !strings.Contains(ansi.Strip(a.frames[27]), "SECRET_TOKEN") {
		t.Fatalf("expected underlying text visible while hovered, got %q", ansi.Strip(a.frames[27]))
	}

	// 4. Moving pointer away restores Shiori smoothly.
	a.pointer(pointer{code: 35, x: 100, y: a.screenY(2)})
	if a.girl.hoverHidden {
		t.Fatal("expected Shiori to reappear after pointer moves away")
	}
	_ = capturePaint(t, a)
	if !strings.ContainsAny(ansi.Strip(a.frames[27]), "▀▄█") {
		t.Fatalf("expected Shiori back on row 27 after hover cleared, got %q", ansi.Strip(a.frames[27]))
	}
}

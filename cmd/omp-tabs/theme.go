package main

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

type themePalette struct {
	Dark    bool   `json:"dark"`
	Ground  string `json:"ground,omitempty"`
	Surface string `json:"surface,omitempty"`
	Text    string `json:"text,omitempty"`
	Accent  string `json:"accent,omitempty"`
	Border  string `json:"border,omitempty"`
	Muted   string `json:"muted,omitempty"`
	Dim     string `json:"dim,omitempty"`
	Success string `json:"success,omitempty"`
	Warning string `json:"warning,omitempty"`
	Error   string `json:"error,omitempty"`
	Notice  string `json:"notice,omitempty"`
}

func classicThemePalette() themePalette {
	return themePalette{
		Dark:    true,
		Ground:  "#0a0a0a",
		Surface: "#1c1c1f",
		Text:    "#f8f8f8",
		Accent:  "#8cc1fe",
		Border:  "#484f5c",
		Muted:   "#898989",
		Dim:     "#69717c",
		Success: "#83cda2",
		Warning: "#ffc16c",
		Error:   "#ff7070",
		Notice:  "#c696ff",
	}
}

func validHexColor(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func parseHexRGB(s string, fallback rgbColor) rgbColor {
	s = strings.TrimSpace(s)
	if !validHexColor(s) {
		return fallback
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return fallback
	}
	return rgbColor{
		r: int((v >> 16) & 0xff),
		g: int((v >> 8) & 0xff),
		b: int(v & 0xff),
	}
}

func rgbToHex(c rgbColor) string {
	const hex = "0123456789abcdef"
	buf := [7]byte{'#'}
	for i, ch := range [3]int{clampByte(c.r), clampByte(c.g), clampByte(c.b)} {
		buf[1+i*2] = hex[ch>>4]
		buf[2+i*2] = hex[ch&0xf]
	}
	return string(buf[:])
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func luminance(c rgbColor) float64 {
	return (0.2126*float64(c.r) + 0.7152*float64(c.g) + 0.0722*float64(c.b)) / 255.0
}

func bgRGBANSI(c rgbColor) string {
	var buf [24]byte
	out := append(buf[:0], "\x1b[48;2;"...)
	out = strconv.AppendInt(out, int64(clampByte(c.r)), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(clampByte(c.g)), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(clampByte(c.b)), 10)
	out = append(out, 'm')
	return string(out)
}

func resolveThemeToken(raw string, vars map[string]any, depth int) string {
	if depth > 8 {
		return ""
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if validHexColor(s) {
		return strings.ToLower(s)
	}
	if v, ok := vars[s]; ok {
		if str, ok := v.(string); ok {
			return resolveThemeToken(str, vars, depth+1)
		}
	}
	return ""
}

// parseThemeJSON parses an OMP JSON theme document, resolving recursive vars
// references and inferring light/dark polarity from luminance.
func parseThemeJSON(data []byte) (name string, pal themePalette, ok bool) {
	var doc struct {
		Name   string         `json:"name"`
		Vars   map[string]any `json:"vars"`
		Colors map[string]any `json:"colors"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Colors) == 0 {
		return "", themePalette{}, false
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if raw, exists := doc.Colors[k]; exists {
				if str, isStr := raw.(string); isStr {
					if hex := resolveThemeToken(str, doc.Vars, 0); hex != "" {
						return hex
					}
				}
			}
			if raw, exists := doc.Vars[k]; exists {
				if str, isStr := raw.(string); isStr {
					if hex := resolveThemeToken(str, doc.Vars, 0); hex != "" {
						return hex
					}
				}
			}
		}
		return ""
	}

	ground := get("background", "ground")
	surface := get("surface", "toolPendingBg", "userMessageBg", "customMessageBg")
	text := get("text", "userMessageText")
	accent := get("accent", "borderAccent", "toolTitle")
	border := get("border", "borderMuted")
	muted := get("muted", "toolDiffContext")
	dim := get("dim", "borderMuted")
	success := get("success", "toolDiffAdded")
	warning := get("warning", "statusLineSpend")
	errCol := get("error", "toolDiffRemoved")
	notice := get("customMessageLabel", "statusLineSubagents", "thinkingMedium")

	if accent == "" && text == "" && ground == "" {
		return "", themePalette{}, false
	}

	dark := true
	if ground != "" {
		dark = luminance(parseHexRGB(ground, rgbColor{10, 10, 10})) < 0.5
	} else if surface != "" {
		dark = luminance(parseHexRGB(surface, rgbColor{28, 28, 31})) < 0.5
	} else if text != "" {
		dark = luminance(parseHexRGB(text, rgbColor{240, 240, 240})) > 0.5
	}

	base := classicThemePalette()
	if !dark {
		base = builtinThemeFallbacks["light"]
	}
	pick := func(v, fb string) string {
		if validHexColor(v) {
			return strings.ToLower(v)
		}
		return fb
	}
	pal = themePalette{
		Dark:    dark,
		Ground:  pick(ground, base.Ground),
		Surface: pick(surface, base.Surface),
		Text:    pick(text, base.Text),
		Accent:  pick(accent, base.Accent),
		Border:  pick(border, base.Border),
		Muted:   pick(muted, base.Muted),
		Dim:     pick(dim, base.Dim),
		Success: pick(success, base.Success),
		Warning: pick(warning, base.Warning),
		Error:   pick(errCol, base.Error),
		Notice:  pick(notice, base.Notice),
	}
	return strings.TrimSpace(doc.Name), pal, true
}

func normalizePalette(pal themePalette, accentOverride string) themePalette {
	base := classicThemePalette()
	if !pal.Dark {
		base = builtinThemeFallbacks["light"]
	}
	pick := func(v, fb string) string {
		if validHexColor(v) {
			return strings.ToLower(v)
		}
		return fb
	}
	out := themePalette{
		Dark:    pal.Dark,
		Ground:  pick(pal.Ground, base.Ground),
		Surface: pick(pal.Surface, base.Surface),
		Text:    pick(pal.Text, base.Text),
		Accent:  pick(pal.Accent, base.Accent),
		Border:  pick(pal.Border, base.Border),
		Muted:   pick(pal.Muted, base.Muted),
		Dim:     pick(pal.Dim, base.Dim),
		Success: pick(pal.Success, base.Success),
		Warning: pick(pal.Warning, base.Warning),
		Error:   pick(pal.Error, base.Error),
		Notice:  pick(pal.Notice, base.Notice),
	}
	if validHexColor(accentOverride) {
		out.Accent = strings.ToLower(strings.TrimSpace(accentOverride))
		// Gently tint the border toward the custom accent so chrome stays cohesive.
		borderRGB := parseHexRGB(out.Border, parseHexRGB(base.Border, rgbColor{72, 79, 92}))
		accRGB := parseHexRGB(out.Accent, parseHexRGB(base.Accent, rgbColor{140, 193, 254}))
		out.Border = rgbToHex(mixRGB(borderRGB, accRGB, 0.22))
	}
	return out
}

func isClassicPalette(pal themePalette, accentOverride string) bool {
	if validHexColor(accentOverride) {
		return false
	}
	c := classicThemePalette()
	return pal.Dark &&
		strings.EqualFold(pal.Ground, c.Ground) &&
		strings.EqualFold(pal.Surface, c.Surface) &&
		strings.EqualFold(pal.Accent, c.Accent) &&
		strings.EqualFold(pal.Text, c.Text) &&
		strings.EqualFold(pal.Error, c.Error)
}

func contrastFG(bg rgbColor) rgbColor {
	if luminance(bg) > 0.55 {
		return rgbColor{20, 22, 26}
	}
	return rgbColor{248, 248, 248}
}

func applyClassicUITheme() {
	bg = "\x1b[48;2;10;10;10m"
	muted = "\x1b[38;2;137;137;137m"
	pale = "\x1b[38;2;248;248;248m"
	accent = "\x1b[38;2;140;193;254m"
	highlight = "\x1b[48;2;34;34;34m"

	stateBlue = accent
	stateAmber = "\x1b[38;2;255;193;108m"
	stateRed = "\x1b[38;2;255;112;112m"
	statePurple = "\x1b[38;2;198;150;255m"
	stateGreen = "\x1b[38;2;131;205;162m"
	stateDim = "\x1b[38;2;105;113;124m"
	activeBar = "\x1b[48;2;40;45;58m"
	activePlain = activeBar + pale + "\x1b[1m"
	activeStyle = activePlain + "\x1b[4m"
	barText = "\x1b[38;2;205;209;215m"
	hintStyle = highlight + stateAmber + "\x1b[1m"

	rgbBG = rgbColor{10, 10, 10}
	rgbWhite = rgbColor{255, 255, 255}
	rgbBlue = rgbColor{140, 193, 254}
	rgbAmber = rgbColor{255, 193, 108}
	rgbRed = rgbColor{255, 112, 112}
	rgbPurple = rgbColor{198, 150, 255}
	rgbGreen = rgbColor{131, 205, 162}
	rgbDim = rgbColor{105, 113, 124}

	panelBG = "\x1b[48;2;28;28;31m"
	sideHoverBG = "\x1b[48;2;36;39;46m"
	selectedBG = "\x1b[48;2;49;53;62m"
	sideFocusBG = "\x1b[48;2;45;65;85m"
	sideItemText = "\x1b[38;2;210;211;216m"
	panelEdge = "\x1b[38;2;72;79;92m"

	backdropDim = "\x1b[38;2;78;84;96m"
	scrollThumbColor = "\x1b[38;2;126;140;162m"

	findCurrentStyle = "\x1b[48;2;250;204;21m\x1b[38;2;20;20;20m\x1b[1m"
	findOtherStyle = "\x1b[48;2;92;80;38m\x1b[38;2;248;248;248m"
	findBarBG = "\x1b[48;2;28;32;40m"
	findErrFG = "\x1b[38;2;255;170;90m"

	cardFocusBG = "\x1b[48;2;26;32;44m"
	cardFocusBar = accent + "▎\x1b[39m"
	cardHoverText = "\x1b[38;2;232;238;246m"
	cardHoverTail = accent + "\x1b[1m"
	cardHoverDimReplacer = buildCardHoverDimReplacer(
		rgbColor{93, 104, 119},
		rgbColor{139, 153, 171},
		rgbColor{137, 137, 137},
		rgbColor{105, 113, 124},
	)

	subGreen = "\x1b[38;2;131;205;162m"
	subAmber = "\x1b[38;2;240;187;107m"
	subRed = "\x1b[38;2;242;133;128m"
	subDim = "\x1b[38;2;93;104;119m"
	subBright = "\x1b[38;2;215;225;237m"

	selectionStyle = "\x1b[48;2;59;97;147m\x1b[38;2;255;255;255m"
	promptHeaderFG = "\x1b[38;2;255;193;108m"
}

func buildCardHoverDimReplacer(c1, c2, c3, c4 rgbColor) *strings.Replacer {
	return strings.NewReplacer(
		rgbANSI(c1), cardHoverText,
		rgbANSI(c2), cardHoverText,
		rgbANSI(c3), cardHoverText,
		rgbANSI(c4), cardHoverText,
		"\x1b[38;2;93;104;119m", cardHoverText,
		"\x1b[38;2;139;153;171m", cardHoverText,
		"\x1b[38;2;137;137;137m", cardHoverText,
		"\x1b[38;2;105;113;124m", cardHoverText,
	)
}

var (
	activeThemePalette = classicThemePalette()
	activeThemeAccent  = ""
)

// applyUITheme recomputes all launcher ANSI colors from pal and optional
// accentOverride so the top bar, sidebar, settings, overlays, search bar,
// subsession dock, and card highlights follow the active OMP theme.
func applyUITheme(pal themePalette, accentOverride string) {
	pal = normalizePalette(pal, accentOverride)
	activeThemePalette = pal
	activeThemeAccent = strings.ToLower(strings.TrimSpace(accentOverride))

	if isClassicPalette(pal, accentOverride) {
		applyClassicUITheme()
		return
	}

	ground := parseHexRGB(pal.Ground, rgbColor{10, 10, 10})
	surface := parseHexRGB(pal.Surface, rgbColor{28, 28, 31})
	text := parseHexRGB(pal.Text, rgbColor{248, 248, 248})
	acc := parseHexRGB(pal.Accent, rgbColor{140, 193, 254})
	border := parseHexRGB(pal.Border, rgbColor{72, 79, 92})
	mut := parseHexRGB(pal.Muted, rgbColor{137, 137, 137})
	dim := parseHexRGB(pal.Dim, rgbColor{105, 113, 124})
	okCol := parseHexRGB(pal.Success, rgbColor{131, 205, 162})
	warnCol := parseHexRGB(pal.Warning, rgbColor{255, 193, 108})
	errCol := parseHexRGB(pal.Error, rgbColor{255, 112, 112})
	noticeCol := parseHexRGB(pal.Notice, rgbColor{198, 150, 255})

	// Ensure distinct elevation steps for both dark and light themes.
	panel := surface
	if math.Abs(luminance(panel)-luminance(ground)) < 0.02 {
		panel = mixRGB(ground, text, 0.07)
	}
	hoverBg := mixRGB(panel, text, 0.06)
	selBg := mixRGB(panel, acc, 0.16)
	activeTabBg := mixRGB(ground, acc, 0.18)
	if !pal.Dark {
		hoverBg = mixRGB(panel, text, 0.05)
		selBg = mixRGB(panel, acc, 0.14)
		activeTabBg = mixRGB(ground, acc, 0.14)
	}
	focusRowBg := mixRGB(panel, acc, 0.28)
	highBg := mixRGB(ground, text, 0.11)
	barFG := mixRGB(mut, text, 0.65)
	brightText := mixRGB(text, contrastFG(ground), 0.15)
	if pal.Dark {
		brightText = mixRGB(text, rgbColor{255, 255, 255}, 0.18)
	} else {
		brightText = mixRGB(text, rgbColor{0, 0, 0}, 0.15)
	}

	bg = bgRGBANSI(ground)
	muted = rgbANSI(mut)
	pale = rgbANSI(brightText)
	accent = rgbANSI(acc)
	highlight = bgRGBANSI(highBg)

	stateBlue = accent
	stateAmber = rgbANSI(warnCol)
	stateRed = rgbANSI(errCol)
	statePurple = rgbANSI(noticeCol)
	stateGreen = rgbANSI(okCol)
	stateDim = rgbANSI(dim)
	activeBar = bgRGBANSI(activeTabBg)
	activePlain = activeBar + pale + "\x1b[1m"
	activeStyle = activePlain + "\x1b[4m"
	barText = rgbANSI(barFG)
	hintStyle = highlight + stateAmber + "\x1b[1m"

	rgbBG = ground
	rgbWhite = contrastFG(ground)
	rgbBlue = acc
	rgbAmber = warnCol
	rgbRed = errCol
	rgbPurple = noticeCol
	rgbGreen = okCol
	rgbDim = dim

	panelBG = bgRGBANSI(panel)
	sideHoverBG = bgRGBANSI(hoverBg)
	selectedBG = bgRGBANSI(selBg)
	sideFocusBG = bgRGBANSI(focusRowBg)
	sideItemText = rgbANSI(mixRGB(mut, text, 0.72))
	panelEdge = rgbANSI(border)

	backdropDim = rgbANSI(mixRGB(ground, mut, 0.42))
	scrollThumbColor = rgbANSI(mixRGB(border, mut, 0.5))

	findCurBG := warnCol
	findOtherBG := mixRGB(ground, warnCol, 0.34)
	findCurrentStyle = bgRGBANSI(findCurBG) + rgbANSI(contrastFG(findCurBG)) + "\x1b[1m"
	findOtherStyle = bgRGBANSI(findOtherBG) + rgbANSI(contrastFG(findOtherBG))
	findBarBG = bgRGBANSI(mixRGB(ground, panel, 0.85))
	findErrFG = rgbANSI(mixRGB(warnCol, errCol, 0.45))

	cardFocusBG = bgRGBANSI(mixRGB(ground, acc, 0.12))
	cardFocusBar = accent + "▎\x1b[39m"
	cardHoverText = rgbANSI(brightText)
	cardHoverTail = accent + "\x1b[1m"
	cardHoverDimReplacer = buildCardHoverDimReplacer(dim, mut, mixRGB(dim, mut, 0.5), border)

	subGreen = stateGreen
	subAmber = stateAmber
	subRed = stateRed
	subDim = stateDim
	subBright = rgbANSI(text)

	selHighlightBG := mixRGB(ground, acc, 0.38)
	selectionStyle = bgRGBANSI(selHighlightBG) + rgbANSI(contrastFG(selHighlightBG))
	promptHeaderFG = stateAmber
}

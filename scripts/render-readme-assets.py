#!/usr/bin/env python3
"""Render high-DPI README showcase visuals (PNG + animated GIFs) directly from
OMP Tabs' real embedded pixel assets (cmd/omp-tabs/girl_art.json.gz & girl_pet.json).

Outputs into docs/assets/:
  - hero-banner.png        (1280x540 hero banner: terminal UI + pixel Shiori)
  - shiori-welcome.gif     (960x520 animated Shiori welcome stage entrance + breeze)
  - workspace-live.gif     (960x540 live multi-tab workspace + foldable cards + Mini Shiori)
  - subsessions-tree.png   (960x500 session tree sidebar + subsessions + Buddy IRC)
"""

from __future__ import annotations

import base64
import gzip
import json
import math
import os
from pathlib import Path
from typing import Dict, List, Tuple

from PIL import Image, ImageDraw, ImageFilter, ImageFont

ROOT = Path(__file__).resolve().parent.parent
OUT_DIR = ROOT / "docs" / "assets"
ART_PATH = ROOT / "cmd" / "omp-tabs" / "girl_art.json.gz"
PET_PATH = ROOT / "cmd" / "omp-tabs" / "girl_pet.json"

# Brand palette derived from Shiori + OMP Tabs dark theme
BG_OUTER = (11, 14, 20)        # #0B0E14
BG_TERM = (17, 20, 28)         # #11141C
BG_TITLEBAR = (22, 26, 36)     # #161A24
BG_TABBAR = (20, 24, 34)       # #141822
BG_TAB_ACT = (31, 37, 52)      # #1F2534
BG_SIDEBAR = (15, 18, 25)      # #0F1219
BG_PANEL = (24, 29, 41)        # #181D29
BORDER_WIN = (44, 52, 68)      # #2C3444
BORDER_SUB = (36, 43, 58)      # #242B3A

GOLD_BRIGHT = (245, 214, 130)  # #F5D682
GOLD_WARM = (234, 206, 148)    # #EACE94
CREAM = (238, 228, 210)        # #EEE4D2
SAGE = (150, 178, 132)         # #96B284
SAGE_DEEP = (116, 156, 110)    # #749C6E
RIBBON = (194, 78, 94)         # #C24E5E
RULE_MAGENTA = (176, 86, 148)  # subtle theme editor border
RULE_GOLD = (146, 132, 96)

TEXT_MAIN = (229, 233, 242)    # #E5E9F2
TEXT_SUB = (160, 170, 190)     # #A0AABE
TEXT_DIM = (106, 116, 138)     # #6A748A
TEXT_MUTED = (82, 91, 112)     # #525B70

STATE_GREEN = (110, 208, 140)
STATE_BLUE = (104, 174, 255)
STATE_AMBER = (245, 188, 86)
STATE_RED = (238, 102, 112)
STATE_PURPLE = (188, 138, 255)
STATE_CYAN = (108, 214, 214)

FONT_DIR = Path("C:/Windows/Fonts")


def load_font(names: List[str], size: int) -> ImageFont.FreeTypeFont:
    for name in names:
        p = FONT_DIR / name
        if p.exists():
            return ImageFont.truetype(str(p), size)
    return ImageFont.load_default()


FONT_MONO_13 = load_font(["CascadiaMono.ttf", "consola.ttf"], 13)
FONT_MONO_14 = load_font(["CascadiaMono.ttf", "consola.ttf"], 14)
FONT_MONO_15 = load_font(["CascadiaMono.ttf", "consola.ttf"], 15)
FONT_MONO_16 = load_font(["CascadiaMono.ttf", "consola.ttf"], 16)
FONT_MONO_B14 = load_font(["consolab.ttf", "CascadiaMono.ttf"], 14)
FONT_MONO_B15 = load_font(["consolab.ttf", "CascadiaMono.ttf"], 15)
FONT_UI_13 = load_font(["segoeui.ttf", "msyh.ttc"], 13)
FONT_UI_14 = load_font(["segoeui.ttf", "msyh.ttc"], 14)
FONT_UI_B14 = load_font(["segoeuib.ttf", "msyhbd.ttc"], 14)
FONT_UI_B16 = load_font(["segoeuib.ttf", "msyhbd.ttc"], 16)
FONT_UI_18 = load_font(["segoeui.ttf", "msyh.ttc"], 18)
FONT_UI_B46 = load_font(["segoeuib.ttf", "CascadiaCode.ttf"], 46)
FONT_UI_B52 = load_font(["segoeuib.ttf", "CascadiaCode.ttf"], 52)
FONT_SYM_14 = load_font(["seguisym.ttf", "CascadiaMono.ttf"], 14)


def hex_rgb(hx: str) -> Tuple[int, int, int]:
    hx = hx.lstrip("#")
    return (int(hx[0:2], 16), int(hx[2:4], 16), int(hx[4:6], 16))


# ── Decode embedded Shiori portrait & mini sprites ────────────────────────────

class ShioriAssets:
    def __init__(self) -> None:
        with gzip.open(ART_PATH, "rt", encoding="utf-8") as f:
            self.art = json.load(f)
        with open(PET_PATH, "r", encoding="utf-8") as f:
            self.pet = json.load(f)
        self._tier_cache: Dict[str, dict] = {}
        self._pet_pal = {k: hex_rgb(v) for k, v in self.pet["palette"].items()}

    def _decode_tier(self, tier: str) -> dict:
        if tier in self._tier_cache:
            return self._tier_cache[tier]
        tp = self.art["tiers"][tier]
        rgb = [hex_rgb(h) for h in tp["palette"]]
        frames: Dict[str, bytearray] = {}

        def resolve(fid: str) -> bytearray:
            if fid in frames:
                return frames[fid]
            spec = tp["frames"][fid]
            if spec.get("raw"):
                buf = bytearray(base64.b64decode(spec["raw"]))
            else:
                buf = bytearray(resolve(spec["base"]))
                for idx, mask, fg, bg in spec["p"]:
                    off = idx * 3
                    buf[off] = mask
                    buf[off + 1] = fg
                    buf[off + 2] = bg
            frames[fid] = buf
            return buf

        for fid in tp["frames"]:
            resolve(fid)
        entry = {"cols": tp["cols"], "rows": tp["rows"], "rgb": rgb, "frames": frames}
        self._tier_cache[tier] = entry
        return entry

    def render_portrait(self, tier: str, frame_id: str, sub_w: int = 3, sub_h: int = 4) -> Image.Image:
        """Render a portrait frame as razor-sharp 2x2 subpixel rectangles (RGBA).
        sub_w x sub_h is the pixel size of each quadrant subpixel (aspect ~3:4 -> ~0.75 cell ratio).
        """
        td = self._decode_tier(tier)
        cols, rows, rgb = td["cols"], td["rows"], td["rgb"]
        buf = td["frames"][frame_id]
        img = Image.new("RGBA", (cols * 2 * sub_w, rows * 2 * sub_h), (0, 0, 0, 0))
        px = img.load()
        for r in range(rows):
            y0 = r * 2 * sub_h
            for c in range(cols):
                off = (r * cols + c) * 3
                mask, fg, bg = buf[off], buf[off + 1], buf[off + 2]
                if mask == 0 or (fg == 255 and bg == 255):
                    continue
                x0 = c * 2 * sub_w
                # Quadrant bit layout matching girlQuadChars:
                # bit0 (1)=TL, bit1 (2)=TR, bit2 (4)=BL, bit3 (8)=BR
                quads = ((0, 0, 1), (1, 0, 2), (0, 1, 4), (1, 1, 8))
                for qx, qy, bit in quads:
                    idx = fg if (mask & bit) else bg
                    if idx == 255:
                        continue
                    col = (*rgb[idx], 255)
                    sx0 = x0 + qx * sub_w
                    sy0 = y0 + qy * sub_h
                    for yy in range(sy0, sy0 + sub_h):
                        for xx in range(sx0, sx0 + sub_w):
                            px[xx, yy] = col
        return img

    def render_mini(self, name: str, scale: int = 5, flip_x: bool = False) -> Image.Image:
        """Render a 16x14 Mini Shiori sprite as razor-sharp pixel art (RGBA)."""
        grid = self.pet["sprites"][name]
        w, h = self.pet["width"], self.pet["height"]
        img = Image.new("RGBA", (w * scale, h * scale), (0, 0, 0, 0))
        px = img.load()
        for y in range(h):
            row = grid[y]
            for x in range(w):
                sx = (w - 1 - x) if flip_x else x
                ch = row[sx]
                if ch not in self._pet_pal:
                    continue
                col = (*self._pet_pal[ch], 255)
                for dy in range(scale):
                    for dx in range(scale):
                        px[x * scale + dx, y * scale + dy] = col
        return img


# ── Shared drawing helpers ────────────────────────────────────────────────────

def make_backdrop(w: int, h: int, glow_left: Tuple[int, int, int] = (92, 72, 34), glow_right: Tuple[int, int, int] = (42, 78, 56)) -> Image.Image:
    base = Image.new("RGBA", (w, h), (*BG_OUTER, 255))
    glow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    gd = ImageDraw.Draw(glow)
    gd.ellipse((-int(w * 0.15), -int(h * 0.35), int(w * 0.55), int(h * 0.85)), fill=(*glow_left, 56))
    gd.ellipse((int(w * 0.45), -int(h * 0.2), int(w * 1.15), int(h * 1.05)), fill=(*glow_right, 64))
    gd.ellipse((int(w * 0.35), int(h * 0.55), int(w * 0.85), int(h * 1.25)), fill=(120, 44, 58, 36))
    glow = glow.filter(ImageFilter.GaussianBlur(radius=85))
    return Image.alpha_composite(base, glow)


def draw_terminal_shell(
    img: Image.Image,
    x0: int,
    y0: int,
    x1: int,
    y1: int,
    title: str,
    tabs: List[dict],
    show_altb: bool = True,
) -> Tuple[int, int, int, int]:
    """Draws an elevated dark terminal frame + titlebar + adaptive OMP Tabs bar.
    Returns (content_x0, content_y0, content_x1, content_y1)."""
    # Soft drop shadow
    shadow = Image.new("RGBA", img.size, (0, 0, 0, 0))
    sd = ImageDraw.Draw(shadow)
    sd.rounded_rectangle((x0 + 4, y0 + 10, x1 + 4, y1 + 14), radius=14, fill=(0, 0, 0, 140))
    shadow = shadow.filter(ImageFilter.GaussianBlur(radius=18))
    img.alpha_composite(shadow)

    overlay = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(overlay)

    # Main terminal window body
    d.rounded_rectangle((x0, y0, x1, y1), radius=14, fill=(*BG_TERM, 252), outline=(*BORDER_WIN, 255), width=1)

    # Titlebar (34px)
    tb_h = 34
    d.rounded_rectangle((x0 + 1, y0 + 1, x1 - 1, y0 + tb_h), radius=13, fill=(*BG_TITLEBAR, 255))
    d.rectangle((x0 + 1, y0 + tb_h - 12, x1 - 1, y0 + tb_h), fill=(*BG_TITLEBAR, 255))
    d.line((x0 + 1, y0 + tb_h, x1 - 1, y0 + tb_h), fill=(*BORDER_SUB, 255), width=1)

    # Traffic lights
    cy = y0 + tb_h // 2
    for i, c in enumerate(((236, 106, 94), (244, 191, 79), (97, 197, 84))):
        cx = x0 + 20 + i * 19
        d.ellipse((cx - 5, cy - 5, cx + 5, cy + 5), fill=(*c, 255))

    # Centered window title
    tw = d.textlength(title, font=FONT_UI_13)
    d.text(((x0 + x1 - tw) / 2, y0 + 8), title, font=FONT_UI_13, fill=(*TEXT_DIM, 255))

    # OMP Tabs bar (32px)
    bar_y0 = y0 + tb_h + 1
    bar_h = 32
    bar_y1 = bar_y0 + bar_h
    d.rectangle((x0 + 1, bar_y0, x1 - 1, bar_y1), fill=(*BG_TABBAR, 255))
    d.line((x0 + 1, bar_y1, x1 - 1, bar_y1), fill=(*BORDER_SUB, 255), width=1)

    tx = x0 + 10
    for tab in tabs:
        label = tab["label"]
        active = tab.get("active", False)
        pinned = tab.get("pinned", False)
        dot_color = tab.get("dot")
        icon = tab.get("icon")  # "diamond" for Buddy, "bang" for waiting
        font = FONT_UI_B14 if active else FONT_UI_13
        lw = int(d.textlength(label, font=font))
        pad_l = 12
        icon_w = 16 if (dot_color or icon) else 0
        close_w = 18 if (not pinned) else 4
        tab_w = pad_l + icon_w + lw + close_w + 8

        if active:
            d.rounded_rectangle((tx, bar_y0 + 3, tx + tab_w, bar_y1 - 1), radius=6, fill=(*BG_TAB_ACT, 255))
            d.line((tx + 6, bar_y1 - 1, tx + tab_w - 6, bar_y1 - 1), fill=(*GOLD_BRIGHT, 255), width=2)
        else:
            d.line((tx + tab_w, bar_y0 + 8, tx + tab_w, bar_y1 - 8), fill=(*BORDER_SUB, 180), width=1)

        ix = tx + pad_l
        iy = bar_y0 + bar_h // 2
        if icon == "diamond":
            pts = [(ix + 4, iy - 5), (ix + 9, iy), (ix + 4, iy + 5), (ix - 1, iy)]
            d.polygon(pts, outline=(*GOLD_WARM, 255))
        elif icon == "bang":
            d.text((ix + 1, bar_y0 + 6), "!", font=FONT_MONO_B14, fill=(*STATE_AMBER, 255))
        elif dot_color:
            r = 4
            d.ellipse((ix, iy - r, ix + r * 2, iy + r), fill=(*dot_color, 255))

        d.text(
            (ix + icon_w, bar_y0 + (7 if active else 8)),
            label,
            font=font,
            fill=(*(TEXT_MAIN if active else TEXT_SUB), 255),
        )
        if not pinned:
            cx = tx + tab_w - 15
            d.text((cx, bar_y0 + 7), "×", font=FONT_UI_13, fill=(*(TEXT_SUB if active else TEXT_MUTED), 255))
        tx += tab_w + 4

    # Plus button
    d.text((tx + 6, bar_y0 + 7), "+", font=FONT_UI_B14, fill=(*TEXT_DIM, 255))

    # Right [Alt+B] badge
    if show_altb:
        rb = "[Alt+B]"
        rw = d.textlength(rb, font=FONT_MONO_13)
        d.text((x1 - rw - 14, bar_y0 + 8), rb, font=FONT_MONO_13, fill=(*STATE_CYAN, 200))

    img.alpha_composite(overlay)
    return (x0 + 1, bar_y1 + 1, x1 - 1, y1 - 1)


def draw_bottom_editor(
    img: Image.Image,
    cx0: int,
    cy1: int,
    cx1: int,
    prompt_text: str = "",
    model_tag: str = "Claude Opus 4.6 · router  2.0%/700K",
    cwd_text: str = "D:\\workspace\\omp-tabs   main",
    right_footer: str = "Ultra mode   max",
    show_cursor: bool = True,
    rule_color: Tuple[int, int, int] = RULE_MAGENTA,
    model_align: str = "right",
) -> int:
    """Draws the Claude-Code style bottom-pinned Prompt editor.
    Returns editor_top_y (the exact y coordinate of the top horizontal border rule)."""
    overlay = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(overlay)

    footer_y = cy1 - 24
    bot_rule_y = footer_y - 10
    prompt_y = bot_rule_y - 26
    top_rule_y = prompt_y - 10

    # Subtle bottom-editor tint
    d.rectangle((cx0, top_rule_y, cx1, cy1 - 6), fill=(19, 22, 32, 160))

    # Top horizontal rule with model pill
    d.line((cx0 + 14, top_rule_y, cx1 - 14, top_rule_y), fill=(*rule_color, 210), width=1)
    if model_tag:
        mw = int(d.textlength(model_tag, font=FONT_MONO_13))
        if model_align == "left":
            mx = cx0 + 28
        else:
            mx = cx1 - 24 - mw
        d.rectangle((mx - 8, top_rule_y - 9, mx + mw + 8, top_rule_y + 9), fill=(*BG_TERM, 255))
        d.text((mx, top_rule_y - 8), model_tag, font=FONT_MONO_13, fill=(*STATE_CYAN, 230))

    # Prompt line
    px = cx0 + 18
    d.text((px, prompt_y + 2), ">", font=FONT_MONO_B15, fill=(*GOLD_BRIGHT, 255))
    d.text((px + 18, prompt_y + 2), prompt_text, font=FONT_MONO_15, fill=(*TEXT_MAIN, 255))
    if show_cursor:
        cur_x = px + 18 + int(d.textlength(prompt_text, font=FONT_MONO_15)) + 2
        d.rectangle((cur_x, prompt_y + 2, cur_x + 8, prompt_y + 20), fill=(*GOLD_BRIGHT, 225))

    # Bottom horizontal rule
    d.line((cx0 + 14, bot_rule_y, cx1 - 14, bot_rule_y), fill=(*rule_color, 180), width=1)

    # Footer
    d.rounded_rectangle((cx0 + 18, footer_y + 3, cx0 + 29, footer_y + 13), radius=2, fill=(*GOLD_BRIGHT, 230))
    d.text((cx0 + 36, footer_y), cwd_text, font=FONT_MONO_13, fill=(*TEXT_SUB, 255))
    rw = d.textlength(right_footer, font=FONT_MONO_13)
    d.text((cx1 - rw - 18, footer_y), right_footer, font=FONT_MONO_13, fill=(*SAGE, 240))

    img.alpha_composite(overlay)
    return top_rule_y


def draw_gradient_title(img: Image.Image, x: int, y: int, text: str, font: ImageFont.FreeTypeFont) -> None:
    """Renders crisp horizontal warm-gold-to-sage gradient typography."""
    tmp = Image.new("RGBA", img.size, (0, 0, 0, 0))
    td = ImageDraw.Draw(tmp)
    bbox = td.textbbox((x, y), text, font=font)
    w = max(1, bbox[2] - bbox[0])
    h = max(1, bbox[3] - bbox[1])

    mask = Image.new("L", (w + 4, h + 4), 0)
    md = ImageDraw.Draw(mask)
    md.text((-bbox[0] + x + 2, -bbox[1] + y + 2), text, font=font, fill=255)

    grad = Image.new("RGBA", (w + 4, h + 4), (0, 0, 0, 0))
    gpx = grad.load()
    for yy in range(h + 4):
        t = yy / max(1, h + 3)
        r = int(GOLD_BRIGHT[0] * (1 - t) + SAGE[0] * t)
        g = int(GOLD_BRIGHT[1] * (1 - t) + SAGE[1] * t)
        b = int(GOLD_BRIGHT[2] * (1 - t) + SAGE[2] * t)
        for xx in range(w + 4):
            gpx[xx, yy] = (r, g, b, 255)

    grad.putalpha(mask)
    img.alpha_composite(grad, (bbox[0] - 2, bbox[1] - 2))


def draw_pill(d: ImageDraw.ImageDraw, x: int, y: int, text: str, fg: Tuple[int, int, int], bg: Tuple[int, int, int], border: Tuple[int, int, int]) -> int:
    tw = int(d.textlength(text, font=FONT_MONO_13))
    pw = tw + 18
    d.rounded_rectangle((x, y, x + pw, y + 24), radius=12, fill=(*bg, 220), outline=(*border, 200), width=1)
    d.text((x + 9, y + 4), text, font=FONT_MONO_13, fill=(*fg, 255))
    return pw


# ── 1. Hero Banner (1280 x 540 PNG) ───────────────────────────────────────────

def build_hero_banner(assets: ShioriAssets) -> None:
    W, H = 1280, 540
    img = make_backdrop(W, H)

    tabs = [
        {"label": "Buddy", "icon": "diamond", "pinned": True},
        {"label": "Check the build", "dot": STATE_GREEN, "active": True},
        {"label": "Refactor auth", "dot": STATE_BLUE},
        {"label": "Deploy", "icon": "bang"},
    ]
    cx0, cy0, cx1, cy1 = draw_terminal_shell(img, 28, 22, W - 28, H - 22, "omp-tabs  ·  Multi-tab AI Workspace", tabs)

    editor_top_y = draw_bottom_editor(
        img, cx0, cy1, cx1,
        prompt_text="/shiori mini",
        model_tag="Claude Opus 4.6 · router  2.0%/700K",
        cwd_text="D:\\workspace\\omp-tabs   main",
        right_footer="Ultra mode   max",
        show_cursor=True,
        rule_color=RULE_GOLD,
        model_align="left",
    )

    # Render xl Shiori standing flush on editor_top_y
    shiori = assets.render_portrait("xl", "side_3q_wave0", sub_w=3, sub_h=4)
    # Fit height cleanly inside [cy0 + 8, editor_top_y]
    avail_h = editor_top_y - cy0 - 6
    if shiori.height > avail_h:
        scale = avail_h / shiori.height
        shiori = shiori.resize((int(shiori.width * scale), avail_h), Image.Resampling.NEAREST)
    sx = cx1 - shiori.width - 34
    sy = editor_top_y - shiori.height
    img.alpha_composite(shiori, (sx, sy))

    # Left side hero content
    lx = cx0 + 54
    ly = cy0 + 42
    draw_gradient_title(img, lx, ly, "OMP TABS", FONT_UI_B52)

    ov = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(ov)

    # Crimson ribbon accent bar
    bar_y = ly + 72
    d.line((lx, bar_y, lx + 42, bar_y), fill=(*RIBBON, 240), width=2)
    d.polygon([(lx + 54, bar_y - 5), (lx + 59, bar_y), (lx + 54, bar_y + 5), (lx + 49, bar_y)], fill=(*GOLD_BRIGHT, 255))
    d.line((lx + 66, bar_y, lx + 292, bar_y), fill=(*RIBBON, 210), width=2)
    d.polygon([(lx + 304, bar_y - 5), (lx + 309, bar_y), (lx + 304, bar_y + 5), (lx + 299, bar_y)], fill=(*GOLD_BRIGHT, 255))
    d.line((lx + 316, bar_y, lx + 358, bar_y), fill=(*RIBBON, 240), width=2)

    d.text((lx, bar_y + 18), "Multi-tab AI Workspace & Terminal Orchestrator for Oh My Pi", font=FONT_UI_18, fill=(*CREAM, 255))
    d.text((lx, bar_y + 48), "Parallel sessions · Borderless foldable cards · Project Buddy · Subsessions · Shiori", font=FONT_UI_14, fill=(*SAGE, 245))

    # Feature pills
    py = bar_y + 88
    px = lx
    for label, fg in [
        ("15 Parallel Tabs", GOLD_BRIGHT),
        ("Bottom Composer", STATE_CYAN),
        ("AgentMesh IRC", STATE_PURPLE),
        ("Shiori TUI", SAGE),
    ]:
        pw = draw_pill(d, px, py, label, fg, BG_PANEL, BORDER_WIN)
        px += pw + 10

    # Subtle live startup lines
    d.text((lx, py + 44), "Connected to MCP servers: cairn, browse, magpie-artifacts", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
    d.text((lx, py + 66), "Tips: /shiori mini  ·  Alt+P quick switcher  ·  Ctrl+Q attention jump", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

    # Mini Shiori peeking playfully next to the prompt top rule in the open center gap
    mini = assets.render_mini("wave1", scale=4, flip_x=False)
    img.alpha_composite(ov)
    img.alpha_composite(mini, (lx + 520, editor_top_y - mini.height))

    img.convert("RGB").save(OUT_DIR / "hero-banner.png", "PNG", optimize=True)
    print("Wrote hero-banner.png")


# ── 2. Shiori Welcome Stage Animated GIF (960 x 520) ──────────────────────────

def build_shiori_welcome_gif(assets: ShioriAssets) -> None:
    W, H = 960, 520
    # Build static base terminal canvas once
    base = make_backdrop(W, H)
    tabs = [
        {"label": "Buddy", "icon": "diamond", "pinned": True},
        {"label": "New session", "dot": STATE_GREEN, "active": True},
    ]
    cx0, cy0, cx1, cy1 = draw_terminal_shell(base, 22, 18, W - 22, H - 18, "omp-tabs  ·  /shiori welcome", tabs)
    editor_top_y = draw_bottom_editor(
        base, cx0, cy1, cx1,
        prompt_text="",
        model_tag="DeepSeek V4.1 · router  0.4%/700K",
        cwd_text="D:\\workspace\\omp-tabs   main",
        right_footer="/shiori auto   max",
        show_cursor=False,
        rule_color=RULE_GOLD,
        model_align="left",
    )

    lx = cx0 + 42
    ly = cy0 + 48
    draw_gradient_title(base, lx, ly, "OMP TABS", FONT_UI_B46)
    ov = Image.new("RGBA", base.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(ov)
    bar_y = ly + 66
    d.line((lx, bar_y, lx + 278, bar_y), fill=(*RIBBON, 220), width=2)
    d.text((lx, bar_y + 18), "Multi-tab AI Workspace · Terminal Orchestrator", font=FONT_UI_14, fill=(*CREAM, 255))
    d.text((lx, bar_y + 48), "Connected to MCP servers: cairn, browse", font=FONT_MONO_13, fill=(*SAGE, 240))
    d.text((lx, bar_y + 72), "Tabs  ·  Buddy  ·  Subsessions  ·  Workflows", font=FONT_MONO_13, fill=(*TEXT_SUB, 230))
    d.text((lx, bar_y + 102), "Tips: /shiori mini  ·  Alt+T new tab  ·  Alt+P switcher", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
    base.alpha_composite(ov)

    # Sequence: entrance + 8-frame breathing hair breeze + blink + settle
    seq = [
        ("peek", 420, 10),
        ("front", 260, 4),
        ("front_push", 170, 0),
        ("front_glint1", 90, 0),
        ("front_glint2", 100, 0),
        ("front_glint3", 120, 0),
        ("front_push", 160, 0),
        ("shh", 480, 0),
        ("side_3q_halfblink", 80, 0),
        ("side_3q_wave0", 220, 0),
        ("side_3q_wave1", 220, 0),
        ("side_3q_wave2", 220, 0),
        ("side_3q_wave3", 220, 0),
        ("side_3q_wave4", 220, 0),
        ("side_3q_wave5", 220, 0),
        ("side_3q_wave6", 220, 0),
        ("side_3q_wave7", 220, 0),
        ("side_3q_wave0", 220, 0),
        ("side_3q_halfblink", 80, 0),
        ("side_3q_blink", 110, 0),
        ("side_3q_halfblink", 80, 0),
        ("side_3q_wave1", 220, 0),
        ("side_3q_wave2", 220, 0),
        ("side_3q_wave3", 220, 0),
        ("side_3q_wave4", 220, 0),
        ("side_3q_wave5", 220, 0),
        ("side_3q_wave6", 220, 0),
        ("side_3q_wave7", 220, 0),
    ]

    avail_h = editor_top_y - cy0 - 6
    frames_rgb: List[Image.Image] = []
    durations: List[int] = []

    for idx, (fid, dur, slide_px) in enumerate(seq):
        frame = base.copy()
        sp = assets.render_portrait("lg", fid, sub_w=3, sub_h=4)
        if sp.height > avail_h:
            sc = avail_h / sp.height
            sp = sp.resize((int(sp.width * sc), avail_h), Image.Resampling.NEAREST)
        sx = cx1 - sp.width - 28 + slide_px
        sy = editor_top_y - sp.height
        frame.alpha_composite(sp, (sx, sy))

        # Blink cursor in bottom prompt
        if idx % 2 == 0:
            fd = ImageDraw.Draw(frame)
            fd.rectangle((cx0 + 36, editor_top_y + 12, cx0 + 44, editor_top_y + 30), fill=(*GOLD_BRIGHT, 220))

        frames_rgb.append(frame.convert("RGB").quantize(colors=160, method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE))
        durations.append(dur)

    frames_rgb[0].save(
        OUT_DIR / "shiori-welcome.gif",
        save_all=True,
        append_images=frames_rgb[1:],
        duration=durations,
        loop=0,
        optimize=True,
    )
    print(f"Wrote shiori-welcome.gif ({os.path.getsize(OUT_DIR / 'shiori-welcome.gif') / 1024:.1f} KB)")


# ── 3. Live Workspace + Foldable Cards + Mini Shiori Animated GIF (960 x 540) ─

def build_workspace_live_gif(assets: ShioriAssets) -> None:
    W, H = 960, 540
    # Animation timeline: Mini Shiori walks across roof, pauses to read, celebrates on finish!
    steps = [
        # (pet_sprite, pet_x, flip_x, working, dot_pulse, elapsed_s, prompt_text, dur_ms)
        ("walk1", 516, True, True, 0.9, "4.0s", "", 170),
        ("walk2", 502, True, True, 0.6, "4.1s", "", 170),
        ("walk3", 488, True, True, 0.35, "4.2s", "", 170),
        ("walk4", 474, True, True, 0.6, "4.3s", "", 170),
        ("walk1", 460, True, True, 0.9, "4.4s", "", 170),
        ("walk2", 446, True, True, 0.7, "4.5s", "", 170),
        ("busy1", 440, True, True, 0.4, "4.6s", "", 220),
        ("busy2", 440, True, True, 0.85, "4.8s", "", 220),
        ("busy1", 440, True, True, 0.5, "5.0s", "", 220),
        ("busy2", 440, True, True, 0.95, "5.2s", "", 220),
        # Task finishes -> green dot + Shiori celebrates (jump -> dance -> wave -> read)!
        ("jump", 440, False, False, 1.0, "5.4s", "", 210),
        ("dance", 440, False, False, 1.0, "5.4s", "", 230),
        ("jump", 440, False, False, 1.0, "5.4s", "", 210),
        ("wave1", 440, False, False, 1.0, "5.4s", "", 220),
        ("wave2", 440, False, False, 1.0, "5.4s", "", 220),
        ("wave1", 440, False, False, 1.0, "5.4s", "", 220),
        ("read1", 440, False, False, 1.0, "5.4s", "ship it", 380),
        ("read2", 440, False, False, 1.0, "5.4s", "ship it", 380),
        ("read3", 440, False, False, 1.0, "5.4s", "ship it", 380),
        ("read1", 440, False, False, 1.0, "5.4s", "ship it", 380),
        ("walk1", 458, False, False, 1.0, "5.4s", "ship it", 170),
        ("walk2", 476, False, False, 1.0, "5.4s", "ship it", 170),
        ("walk3", 494, False, False, 1.0, "5.4s", "ship it", 170),
        ("walk4", 512, False, False, 1.0, "5.4s", "ship it", 170),
    ]

    frames_q: List[Image.Image] = []
    durations: List[int] = []

    for idx, (sp_name, pet_x, flip_x, working, pulse, elapsed, ptext, dur) in enumerate(steps):
        img = make_backdrop(W, H)
        tabs = [
            {"label": "Buddy", "icon": "diamond", "pinned": True},
            {"label": "Check the build", "dot": (STATE_BLUE if working else STATE_GREEN), "active": True},
            {"label": "API tests", "dot": STATE_BLUE},
            {"label": "Migration", "icon": "bang"},
            {"label": "Docs", "dot": STATE_GREEN},
        ]
        cx0, cy0, cx1, cy1 = draw_terminal_shell(img, 22, 18, W - 22, H - 18, "omp-tabs  ·  Live Workspace & Mini Shiori", tabs)
        editor_top_y = draw_bottom_editor(
            img, cx0, cy1, cx1,
            prompt_text=ptext,
            model_tag="DeepSeek V4.1 Flash · router  2.0%/700K",
            cwd_text="D:\\workspace\\kernel   main",
            right_footer="Ultra mode   max",
            show_cursor=(idx % 2 == 0),
            rule_color=RULE_MAGENTA,
        )

        ov = Image.new("RGBA", img.size, (0, 0, 0, 0))
        d = ImageDraw.Draw(ov)

        x = cx0 + 26
        y = cy0 + 20

        # Sent user card (left thin accent line, fits text width)
        d.line((x, y, x, y + 24), fill=(*GOLD_BRIGHT, 240), width=3)
        d.rounded_rectangle((x + 6, y - 2, x + 420, y + 26), radius=5, fill=(26, 31, 44, 210))
        d.text((x + 16, y + 3), "Build the kernel and verify Multiboot in QEMU.", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))

        y += 42
        # Assistant reply line
        d.ellipse((x, y + 5, x + 8, y + 13), fill=(*CREAM, 240))
        d.text((x + 18, y), "The toolchain is ready. Building and booting in QEMU now.", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))

        y += 30
        # Collapsed command group #1
        d.text((x + 18, y), "Read 2 files, ran 1 command", font=FONT_MONO_14, fill=(*TEXT_DIM, 255))
        d.text((x + 275, y), "#1 ▸", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

        y += 32
        # Active / hovered borderless foldable command group #2 (left accent rail, NO background box!)
        d.line((x - 10, y - 2, x - 10, y + 96), fill=(*GOLD_BRIGHT, 235), width=3)

        b_col = (
            int(STATE_BLUE[0] * (0.45 + 0.55 * pulse)),
            int(STATE_BLUE[1] * (0.45 + 0.55 * pulse)),
            int(STATE_BLUE[2] * (0.45 + 0.55 * pulse)),
        ) if working else STATE_GREEN

        d.ellipse((x, y + 5, x + 8, y + 13), fill=(*b_col, 255))
        hdr = f"Running 2 commands  {elapsed}" if working else f"Ran 2 commands  {elapsed}"
        d.text((x + 18, y), hdr, font=FONT_MONO_B14, fill=(*TEXT_MAIN, 255))
        d.text((x + 260, y), "#2 ▾", font=FONT_MONO_13, fill=(*GOLD_BRIGHT, 240))

        # Step 2.1 (finished green)
        y += 26
        d.text((x + 18, y), "├─", font=FONT_MONO_14, fill=(*BORDER_WIN, 255))
        d.ellipse((x + 42, y + 5, x + 50, y + 13), fill=(*STATE_GREEN, 255))
        d.text((x + 58, y), "Build the kernel", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
        d.text((x + 216, y), "make -C /tmp/kbuild", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
        d.text((x + 392, y), "2.3s  #2.1 ▸", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

        # Step 2.2 (running or finished)
        y += 26
        d.text((x + 18, y), "└─", font=FONT_MONO_14, fill=(*BORDER_WIN, 255))
        d.ellipse((x + 42, y + 5, x + 50, y + 13), fill=(*b_col, 255))
        d.text((x + 58, y), "Boot in QEMU", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
        d.text((x + 178, y), "timeout 8 qemu-system-x86_64 …", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
        d.text((x + 448, y), f"{elapsed}  #2.2 ▸", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

        # Output preview
        y += 24
        d.text((x + 58, y), "└ Multiboot OK — serial console ready", font=FONT_MONO_13, fill=(*SAGE, 240))

        # Bottom-attached working status or completion timestamp
        if working:
            sy = editor_top_y - 32
            # Crisp vector 4-point sparkle icon (zero missing-glyph box)
            scx, scy = x + 4, sy + 8
            d.polygon([(scx, scy - 5), (scx + 2, scy - 2), (scx + 5, scy), (scx + 2, scy + 2),
                       (scx, scy + 5), (scx - 2, scy + 2), (scx - 5, scy), (scx - 2, scy - 2)],
                      fill=(*b_col, 255))
            d.text((x + 16, sy), "Thinking · 1,693 tokens · 23s · Boot in QEMU", font=FONT_MONO_13, fill=(*STATE_BLUE, 235))
            d.text((x + 388, sy), "Esc", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
        else:
            y += 32
            d.ellipse((x, y + 5, x + 8, y + 13), fill=(*STATE_GREEN, 240))
            d.text((x + 18, y), "Kernel built and booted cleanly in QEMU.", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
            d.text((x + 18, y + 22), "23:54", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

        img.alpha_composite(ov)

        # Mini Shiori standing flush on bottom-pinned editor top rule!
        mini = assets.render_mini(sp_name, scale=4, flip_x=flip_x)
        img.alpha_composite(mini, (pet_x, editor_top_y - mini.height))

        frames_q.append(img.convert("RGB").quantize(colors=128, method=Image.Quantize.MEDIANCUT, dither=Image.Dither.NONE))
        durations.append(dur)

    frames_q[0].save(
        OUT_DIR / "workspace-live.gif",
        save_all=True,
        append_images=frames_q[1:],
        duration=durations,
        loop=0,
        optimize=True,
    )
    print(f"Wrote workspace-live.gif ({os.path.getsize(OUT_DIR / 'workspace-live.gif') / 1024:.1f} KB)")


# ── 4. Subsessions, Session Tree & Project Buddy PNG (960 x 500) ──────────────

def build_subsessions_tree_png(assets: ShioriAssets) -> None:
    W, H = 960, 500
    img = make_backdrop(W, H, glow_left=(56, 68, 108), glow_right=(46, 82, 62))
    tabs = [
        {"label": "Buddy", "icon": "diamond", "pinned": True, "active": True},
        {"label": "Auth refactor", "dot": STATE_BLUE},
        {"label": "Win PTY fix", "icon": "bang"},
        {"label": "Release 1.17", "dot": STATE_GREEN},
    ]
    cx0, cy0, cx1, cy1 = draw_terminal_shell(img, 22, 18, W - 22, H - 18, "omp-tabs  ·  Session Tree, Subsessions & Project Buddy", tabs)

    side_w = 278
    sx0, sx1 = cx0, cx0 + side_w
    px0 = sx1 + 1

    ov = Image.new("RGBA", img.size, (0, 0, 0, 0))
    d = ImageDraw.Draw(ov)

    # Left Sidebar background & divider
    d.rectangle((sx0, cy0, sx1, cy1 - 12), fill=(*BG_SIDEBAR, 255))
    d.line((sx1, cy0, sx1, cy1), fill=(*BORDER_WIN, 255), width=1)

    # Sidebar tabs: All | Open | Prompts
    d.rounded_rectangle((sx0 + 12, cy0 + 12, sx0 + 82, cy0 + 34), radius=5, fill=(*BG_TAB_ACT, 255))
    d.text((sx0 + 22, cy0 + 16), "All (8)", font=FONT_MONO_B14, fill=(*GOLD_BRIGHT, 255))
    d.text((sx0 + 96, cy0 + 16), "Open (4)", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
    d.text((sx0 + 174, cy0 + 16), "Prompts", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
    d.line((sx0 + 10, cy0 + 42, sx1 - 10, cy0 + 42), fill=(*BORDER_SUB, 255), width=1)

    # Session Tree rows
    tree_rows = [
        (0, "diamond", None, "Buddy", "pinned", True),
        (0, "v", STATE_BLUE, "Auth refactor", "#1", False),
        (1, "dot", STATE_BLUE, "Fix token refresh", "sub", False),
        (1, "bang", None, "Patch Win PTY", "sub", False),
        (1, "dot", STATE_GREEN, "Audit OAuth scope", "done", False),
        (0, "v", STATE_GREEN, "Release 1.17", "#2", False),
        (1, "dot", TEXT_DIM, "Fork: changelog", "fork", False),
        (0, ">", TEXT_DIM, "TUI bench tuning", "saved", False),
    ]
    ry = cy0 + 54
    for depth, kind, dot, title, tag, selected in tree_rows:
        if selected:
            d.rounded_rectangle((sx0 + 8, ry - 4, sx1 - 8, ry + 24), radius=5, fill=(*BG_TAB_ACT, 230))
            d.line((sx0 + 8, ry - 2, sx0 + 8, ry + 22), fill=(*GOLD_BRIGHT, 255), width=2)
        ix = sx0 + 18 + depth * 18
        if kind == "diamond":
            pts = [(ix + 4, ry + 4), (ix + 9, ry + 9), (ix + 4, ry + 14), (ix - 1, ry + 9)]
            d.polygon(pts, outline=(*GOLD_BRIGHT, 255))
        elif kind == "bang":
            d.text((ix + 1, ry + 1), "!", font=FONT_MONO_B14, fill=(*STATE_AMBER, 255))
        elif kind in ("v", ">"):
            ch = "▾" if kind == "v" else "▸"
            d.text((ix - 4, ry + 1), ch, font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
            if dot:
                d.ellipse((ix + 10, ry + 6, ix + 17, ry + 13), fill=(*dot, 255))
            ix += 10
        elif dot:
            d.ellipse((ix, ry + 6, ix + 7, ry + 13), fill=(*dot, 255))

        d.text((ix + 14, ry + 1), title, font=(FONT_UI_B14 if selected else FONT_UI_13), fill=(*(TEXT_MAIN if selected else TEXT_SUB), 255))
        tw = d.textlength(tag, font=FONT_MONO_13)
        d.text((sx1 - tw - 14, ry + 2), tag, font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))
        ry += 32

    # Sidebar footer hint (fits cleanly within 278px sidebar)
    d.line((sx0 + 10, cy1 - 36, sx1 - 10, cy1 - 36), fill=(*BORDER_SUB, 255), width=1)
    d.text((sx0 + 14, cy1 - 26), "Enter open · V view · M/P tree", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

    # Right main pane: Buddy memory summary + IRC receipt + inline Subsessions list + Bottom Composer
    mx = px0 + 22
    my = cy0 + 20

    # Incoming AgentMesh IRC card
    d.line((mx, my, mx, my + 48), fill=(*STATE_PURPLE, 240), width=3)
    d.text((mx + 12, my), "AgentMesh IRC  ·  Auth refactor → Buddy", font=FONT_MONO_B14, fill=(*STATE_PURPLE, 255))
    d.text((mx + 12, my + 24), "Hook-back receipt: 446 tests green, ready to review PR #42", font=FONT_MONO_13, fill=(*TEXT_MAIN, 255))

    my += 68
    d.ellipse((mx, my + 5, mx + 8, my + 13), fill=(*CREAM, 240))
    d.text((mx + 18, my), "Updated open.md & decisions.md. Subsession #s2 still waits", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
    d.text((mx + 18, my + 22), "for approval on Windows PTY tests — press Alt+J to inspect.", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))

    # Inline Subsessions strip directly above bottom composer
    editor_top_y = draw_bottom_editor(
        img, px0, cy1, cx1,
        prompt_text="Ask #1 to rebase onto main after approval",
        model_tag="Project Buddy · read-only",
        cwd_text="◇ Buddy   5 ledgers synced",
        right_footer="Alt+J subsessions",
        show_cursor=True,
        rule_color=RULE_GOLD,
    )

    sub_y = editor_top_y - 96
    d.line((mx, sub_y, mx, sub_y + 72), fill=(*STATE_CYAN, 210), width=3)
    d.text((mx + 12, sub_y), "Subsessions 2 · Alt+J", font=FONT_MONO_B14, fill=(*STATE_CYAN, 240))

    d.ellipse((mx + 12, sub_y + 29, mx + 20, sub_y + 37), fill=(*STATE_BLUE, 255))
    d.text((mx + 28, sub_y + 24), "Fix token refresh", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
    d.text((mx + 190, sub_y + 25), "bun test auth.test.ts …", font=FONT_MONO_13, fill=(*TEXT_DIM, 255))
    d.text((cx1 - 76, sub_y + 25), "#s1 ▸", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

    d.text((mx + 13, sub_y + 49), "!", font=FONT_MONO_B14, fill=(*STATE_AMBER, 255))
    d.text((mx + 28, sub_y + 49), "Patch Win PTY", font=FONT_MONO_14, fill=(*TEXT_MAIN, 255))
    d.text((mx + 190, sub_y + 50), "Waiting approval · go test", font=FONT_MONO_13, fill=(*STATE_AMBER, 230))
    d.text((cx1 - 76, sub_y + 50), "#s2 ▸", font=FONT_MONO_13, fill=(*TEXT_MUTED, 255))

    img.alpha_composite(ov)

    img.convert("RGB").save(OUT_DIR / "subsessions-tree.png", "PNG", optimize=True)
    print("Wrote subsessions-tree.png")


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    assets = ShioriAssets()
    build_hero_banner(assets)
    build_shiori_welcome_gif(assets)
    build_workspace_live_gif(assets)
    build_subsessions_tree_png(assets)
    print("All README showcase assets rendered into", OUT_DIR)


if __name__ == "__main__":
    main()

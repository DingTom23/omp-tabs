#!/usr/bin/env python3
"""Author pixel-locked 2D animation frames from the 4 master source portraits.

Generates clean, registration-locked RGBA source frames under assets/girl/sources/:
  - front_glint1.png, front_glint2.png : crisp anime diagonal lens glint sweep + sparkle
  - side_3q_halfblink.png              : smooth half-closed eyelid in-between
  - side_3q_blink.png                  : peaceful closed-eye blink (glasses preserved on top)
  - side_3q_sway.png                   : gentle living ahoge micro-sway for idle loop
  - side_3q_glint.png                  : soft lens shimmer during idle

Also saves a zoomed visual QA sheet to assets/girl/art-preview/anim-qa.png.
"""
from __future__ import annotations

import math
from pathlib import Path
import numpy as np
from PIL import Image, ImageDraw, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
SRC_DIR = ROOT / "assets" / "girl" / "sources"
PREVIEW_DIR = ROOT / "assets" / "girl" / "art-preview"


def lens_mask(h: int, w: int, cx: float, cy: float, rx: float, ry: float, deg: float = 0.0) -> np.ndarray:
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)
    dx = xx - cx
    dy = yy - cy
    rad = math.radians(deg)
    ca, sa = math.cos(rad), math.sin(rad)
    ux = dx * ca + dy * sa
    uy = -dx * sa + dy * ca
    return ((ux / rx) ** 2 + (uy / ry) ** 2) <= 1.0


def add_glint_overlay(
    base_img: Image.Image,
    lenses: list[tuple[float, float, float, float, float]],
    sweep_phase: float,
    sparkle_pos: tuple[float, float] | None = None,
    sparkle_size: float = 28.0,
    intensity: float = 0.86,
) -> Image.Image:
    """Paint crisp anime diagonal lens reflection bands clipped strictly inside the oval lenses."""
    arr = np.asarray(base_img.convert("RGBA"), dtype=np.float32)
    h, w, _ = arr.shape
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)

    glint_alpha = np.zeros((h, w), dtype=np.float32)
    for (cx, cy, rx, ry, deg) in lenses:
        in_lens = lens_mask(h, w, cx, cy, rx * 0.92, ry * 0.88, deg)
        # Diagonal coordinate u across each lens in [-1, 1]
        u = ((xx - cx) * 0.82 + (yy - cy) * 0.57) / max(rx, 1.0)
        # Primary bright diagonal band + narrower secondary parallel highlight
        band1 = np.exp(-((u - sweep_phase) / 0.22) ** 4)
        band2 = 0.65 * np.exp(-((u - (sweep_phase + 0.42)) / 0.09) ** 4)
        band = np.clip(band1 + band2, 0.0, 1.0) * intensity
        glint_alpha = np.maximum(glint_alpha, np.where(in_lens, band, 0.0))

    # Crisp soft-warm-white lens reflection
    glint_rgb = np.array([255.0, 253.0, 244.0], dtype=np.float32)
    out = arr.copy()
    for c in range(3):
        out[:, :, c] = arr[:, :, c] * (1.0 - glint_alpha) + glint_rgb[c] * glint_alpha

    img_out = Image.fromarray(np.clip(out, 0, 255).astype(np.uint8), "RGBA")

    # Add a crisp 4-point anime star sparkle at the rim
    if sparkle_pos is not None:
        sx, sy = sparkle_pos
        star = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        d = ImageDraw.Draw(star)
        r_big = sparkle_size
        r_mid = sparkle_size * 0.22
        # Soft warm glow halo
        glow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        gd = ImageDraw.Draw(glow)
        gr = sparkle_size * 0.72
        gd.ellipse([sx - gr, sy - gr, sx + gr, sy + gr], fill=(255, 246, 200, 130))
        glow = glow.filter(ImageFilter.GaussianBlur(radius=sparkle_size * 0.28))
        img_out.alpha_composite(glow)
        # 4-point crisp diamond star
        pts = [
            (sx, sy - r_big),
            (sx + r_mid, sy - r_mid),
            (sx + r_big, sy),
            (sx + r_mid, sy + r_mid),
            (sx, sy + r_big),
            (sx - r_mid, sy + r_mid),
            (sx - r_big, sy),
            (sx - r_mid, sy - r_mid),
        ]
        d.polygon(pts, fill=(255, 255, 252, 245))
        img_out.alpha_composite(star)

    return img_out


def lens_ring_mask(h: int, w: int, lenses: list[tuple[float, float, float, float, float]]) -> np.ndarray:
    """Thin band covering ONLY the actual gold glasses wire rim (never the eye iris!)."""
    ring = np.zeros((h, w), dtype=bool)
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)
    for (cx, cy, rx, ry, deg) in lenses:
        dx = xx - cx
        dy = yy - cy
        rad = math.radians(deg)
        ca, sa = math.cos(rad), math.sin(rad)
        ux = dx * ca + dy * sa
        uy = -dx * sa + dy * ca
        r2 = (ux / rx) ** 2 + (uy / ry) ** 2
        ring |= (r2 >= 0.78) & (r2 <= 1.22)
    return ring


def synthesize_side_eyes(base_img: Image.Image, left_mode: str, right_mode: str, sparkle_wink: bool = False) -> Image.Image:
    """Synthesize pixel-locked eye expressions on side_3q.png.

    Modes per eye ('left' = far eye on image left, 'right' = near eye on image right):
      - 'open'  : untouched original open eye
      - 'half'  : smooth half-closed blink in-between
      - 'blink' : peaceful relaxed downward-arc closed blink
      - 'wink'  : playful happy upward-curved anime wink (^ arc + soft blush boost)
    Preserves foreground chestnut hair bangs and the thin gold glasses rim on top.
    """
    orig = np.asarray(base_img.convert("RGBA"), dtype=np.float32)
    h, w, _ = orig.shape
    out = orig.copy()

    r, g, b = orig[:, :, 0], orig[:, :, 1], orig[:, :, 2]
    side_lenses = [
        (314.0, 404.0, 41.0, 25.0, -5.0),
        (439.0, 391.0, 47.0, 26.0, -6.0),
    ]
    in_rim_ring = lens_ring_mask(h, w, side_lenses)
    yy_i, xx_i = np.mgrid[0:h, 0:w]
    in_bridge = (yy_i >= 378) & (yy_i <= 406) & (xx_i >= 348) & (xx_i <= 400)
    # Warm metallic gold has R > G (unlike olive-green iris where G >= R)
    is_gold_rim = (in_rim_ring | in_bridge) & (r > g * 1.04) & ((r - b) > 35) & ((g - b) > 22) & (r > 95) & (r < 235)

    eye_defs = [
        # Far eye (left side of image)
        {
            "mode": left_mode,
            "x0": 284, "x1": 356,
            "y_top": 344, "y_bot": 394,
            "y_closed": 376, "y_wink": 368,
            "arch": -4.0, "wink_arch": 11.5,
            "wing_l": -4.0, "wing_r": -1.0,
            "lash_w": 6.5, "crease_dy": -13.0,
            "blush_c": (318.0, 408.0),
        },
        # Near eye (right side of image)
        {
            "mode": right_mode,
            "x0": 420, "x1": 518,
            "y_top": 329, "y_bot": 385,
            "y_closed": 365, "y_wink": 358,
            "arch": -5.0, "wink_arch": 13.5,
            "wing_l": -2.0, "wing_r": -6.0,
            "lash_w": 7.8, "crease_dy": -15.0,
            "blush_c": (468.0, 398.0),
        },
    ]

    lash_layer = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    ed = ImageDraw.Draw(lash_layer)

    skin_top = np.array([220.0, 168.0, 148.0])
    skin_mid = np.array([239.0, 194.0, 175.0])
    skin_low = np.array([238.0, 185.0, 166.0])

    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)

    for eye in eye_defs:
        mode = eye["mode"]
        if mode == "open":
            continue
        closure = 0.52 if mode == "half" else 1.0
        is_wink = mode == "wink"

        x0, x1 = eye["x0"], eye["x1"]
        y_top, y_bot = eye["y_top"], eye["y_bot"]
        y_target = eye["y_wink"] if is_wink else eye["y_closed"]
        cx = 0.5 * (x0 + x1)
        rx = 0.5 * (x1 - x0)

        y_lid_curr = y_top + closure * (y_target - y_top)
        t = (xx - cx) / max(rx, 1.0)
        in_x = np.abs(t) <= 1.10
        y_socket_top = (y_top - 11.0) + 22.0 * (t ** 2)
        arch_amp = eye["wink_arch"] if is_wink else ((1.0 - closure) * 14.0 + closure * eye["arch"])
        tilt_wing = 0.0 if is_wink else (np.where(t < 0, eye["wing_l"] * (-t), eye["wing_r"] * t) * closure)
        y_lid_edge = y_lid_curr - arch_amp * (1.0 - t ** 2) + tilt_wing
        y_socket_bot = (y_bot + 4.0) - 10.0 * (t ** 2)
        y_cover_bot = np.where(closure >= 0.90, np.maximum(y_lid_edge + 20.0, y_socket_bot), y_lid_edge + 2.0)

        in_lid = in_x & (yy >= y_socket_top) & (yy <= y_cover_bot)
        is_bang_hair = (yy < y_top + 10) & (r > 82) & ((r - g) > 28) & (r < 175) & (g < 120)
        in_lid &= (~is_bang_hair)

        v = np.clip((yy - y_socket_top) / np.maximum(y_cover_bot - y_socket_top, 1.0), 0.0, 1.0)
        lid_rgb = (
            (1.0 - v)[:, :, None] * skin_top[None, None, :]
            + v[:, :, None] * (skin_mid * 0.65 + skin_low * 0.35)[None, None, :]
        )

        edge_dist = np.minimum(yy - y_socket_top, y_cover_bot - yy)
        x_fade = np.clip((1.10 - np.abs(t)) / 0.18, 0.0, 1.0)
        patch_alpha = np.where(in_lid, np.clip(edge_dist / 4.5, 0.0, 1.0) * x_fade, 0.0)
        patch_alpha = np.where(is_gold_rim, 0.0, patch_alpha)

        for c in range(3):
            out[:, :, c] = out[:, :, c] * (1.0 - patch_alpha) + lid_rgb[:, :, c] * patch_alpha

        # Subtle extra rosy cheek blush underneath a playful wink!
        if is_wink:
            bx, by = eye["blush_c"]
            blush_g = np.exp(-(((xx - bx) / 42.0) ** 2 + ((yy - by) / 22.0) ** 2)) * 0.22
            blush_g = np.where(is_gold_rim | (orig[:, :, 3] < 200), 0.0, blush_g)
            blush_rgb = np.array([235.0, 128.0, 128.0])
            for c in range(3):
                out[:, :, c] = out[:, :, c] * (1.0 - blush_g) + blush_rgb[c] * blush_g

        steps = 44
        pts_top = []
        pts_bot = []
        for i in range(steps + 1):
            ti = -1.00 + 2.00 * (i / steps)
            xi = cx + ti * rx
            if is_wink:
                # Playful happy curved "^" wink arc (slightly lifted outer tip!)
                yi = y_lid_curr - eye["wink_arch"] * (1.0 - ti * ti) - 3.0 * ti
            else:
                arch_val = (1.0 - closure) * 14.0 + closure * eye["arch"]
                wing = (eye["wing_l"] * (-ti) if ti < 0 else eye["wing_r"] * ti) * closure
                yi = y_lid_curr - arch_val * (1.0 - ti * ti) + wing
            profile = max(0.14, math.sin(math.pi * (i / steps)) ** 0.72)
            half_t = eye["lash_w"] * (0.58 if is_wink else 0.50) * profile
            pts_top.append((xi, yi - half_t))
            pts_bot.append((xi, yi + half_t))

        ed.polygon(pts_top + list(reversed(pts_bot)), fill=(48, 28, 26, 248))
        # Cute subtle crease above closed/winked lash
        crease_pts = []
        for i in range(5, steps - 4):
            ti = -1.0 + 2.0 * (i / steps)
            xi = cx + ti * rx * 0.78
            yi = y_lid_curr + eye["crease_dy"] - (9.0 if is_wink else 5.0) * (1.0 - ti * ti)
            crease_pts.append((xi, yi))
        ed.line(crease_pts, fill=(182, 134, 116, 125), width=2)

    lash_layer = lash_layer.filter(ImageFilter.GaussianBlur(radius=0.7))
    lash_arr = np.asarray(lash_layer, dtype=np.float32)
    la = lash_arr[:, :, 3] / 255.0
    la = np.where(is_gold_rim, la * 0.12, la)
    for c in range(3):
        out[:, :, c] = out[:, :, c] * (1.0 - la) + lash_arr[:, :, c] * la

    img_out = Image.fromarray(np.clip(out, 0, 255).astype(np.uint8), "RGBA")

    # Add a tiny playful warm-gold star sparkle beside the winking eye!
    if sparkle_wink:
        sx, sy = 530.0, 344.0
        star = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        d = ImageDraw.Draw(star)
        glow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        gd = ImageDraw.Draw(glow)
        gd.ellipse([sx - 18, sy - 18, sx + 18, sy + 18], fill=(255, 232, 150, 135))
        glow = glow.filter(ImageFilter.GaussianBlur(radius=7.0))
        img_out.alpha_composite(glow)
        r_big, r_mid = 20.0, 4.5
        pts = [
            (sx, sy - r_big), (sx + r_mid, sy - r_mid),
            (sx + r_big, sy), (sx + r_mid, sy + r_mid),
            (sx, sy + r_big), (sx - r_mid, sy + r_mid),
            (sx - r_big, sy), (sx - r_mid, sy - r_mid),
        ]
        d.polygon(pts, fill=(255, 250, 224, 248))
        img_out.alpha_composite(star)

    return img_out


def synthesize_ahoge_sway(base_img: Image.Image, angle_deg: float = -4.2) -> Image.Image:
    """Gently rotate ONLY the free-standing ahoge loop above the hair crown."""
    arr = np.asarray(base_img.convert("RGBA"))
    h, w, _ = arr.shape
    root_x, root_y = 390, 96

    # Curved crown boundary safely above the top contour of the main head hair
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)
    crown_y = 92.0 + 0.0012 * ((xx - 430.0) ** 2)
    ahoge_region = (yy < crown_y) & (xx >= 245) & (xx <= 405) & (arr[:, :, 3] > 8)

    tp_arr = np.zeros_like(arr)
    tp_arr[ahoge_region] = arr[ahoge_region]
    top_patch = Image.fromarray(tp_arr, "RGBA")
    rotated_ahoge = top_patch.rotate(angle_deg, resample=Image.Resampling.BICUBIC, center=(root_x, root_y))

    base_clean = arr.copy()
    base_clean[ahoge_region] = 0
    out = Image.fromarray(base_clean, "RGBA")
    out.alpha_composite(rotated_ahoge)
    return out


def main() -> None:
    PREVIEW_DIR.mkdir(parents=True, exist_ok=True)

    front_push = Image.open(SRC_DIR / "front_push.png").convert("RGBA")
    side_3q = Image.open(SRC_DIR / "side_3q.png").convert("RGBA")

    # 1. Front push glasses glint sweep (2 frames)
    front_lenses = [
        (376.0, 434.0, 46.0, 24.0, 0.0),
        (506.0, 434.0, 46.0, 24.0, 0.0),
    ]
    g1 = add_glint_overlay(front_push, front_lenses, sweep_phase=-0.38, sparkle_pos=(334.0, 422.0), sparkle_size=26.0, intensity=0.84)
    g2 = add_glint_overlay(front_push, front_lenses, sweep_phase=0.28, sparkle_pos=(548.0, 422.0), sparkle_size=32.0, intensity=0.92)
    g1.save(SRC_DIR / "front_glint1.png")
    g2.save(SRC_DIR / "front_glint2.png")

    # 2. Side 3/4 blink (halfblink + full blink) & playful one-eye wink!
    hb = synthesize_side_eyes(side_3q, "half", "half")
    bl = synthesize_side_eyes(side_3q, "blink", "blink")
    wink = synthesize_side_eyes(side_3q, "open", "wink", sparkle_wink=True)
    hb.save(SRC_DIR / "side_3q_halfblink.png")
    bl.save(SRC_DIR / "side_3q_blink.png")
    wink.save(SRC_DIR / "side_3q_wink.png")

    # 3. Side 3/4 playful ahoge spring bounce (left & right) + soft lens shimmer
    sway_l = synthesize_ahoge_sway(side_3q, angle_deg=-5.8)
    sway_r = synthesize_ahoge_sway(side_3q, angle_deg=4.2)
    sway_l.save(SRC_DIR / "side_3q_sway.png")
    sway_r.save(SRC_DIR / "side_3q_sway_r.png")

    side_lenses = [
        (314.0, 404.0, 41.0, 25.0, -5.0),
        (439.0, 391.0, 47.0, 26.0, -6.0),
    ]
    sglint = add_glint_overlay(side_3q, side_lenses, sweep_phase=0.12, sparkle_pos=(482.0, 376.0), sparkle_size=22.0, intensity=0.72)
    sglint.save(SRC_DIR / "side_3q_glint.png")

    # 4. Build zoomed QA sheet to inspect every authored animation frame closely
    qa_items = [
        ("front_push", front_push, (210, 260, 650, 560)),
        ("front_glint1", g1, (210, 260, 650, 560)),
        ("front_glint2", g2, (210, 260, 650, 560)),
        ("side_open", side_3q, (220, 260, 580, 500)),
        ("side_half", hb, (220, 260, 580, 500)),
        ("side_blink", bl, (220, 260, 580, 500)),
        ("side_wink", wink, (220, 260, 580, 500)),
        ("side_glint", sglint, (220, 260, 580, 500)),
    ]
    tw, th = 360, 240
    cols = 4
    rows = 2
    sheet = Image.new("RGB", (cols * tw + (cols + 1) * 10, rows * th + (rows + 1) * 10), (18, 20, 26))
    for i, (_name, im, box) in enumerate(qa_items):
        crop = im.crop(box).resize((tw, th), Image.Resampling.LANCZOS)
        bg = Image.new("RGBA", (tw, th), (24, 26, 34, 255))
        bg.alpha_composite(crop)
        r_idx, c_idx = divmod(i, cols)
        sheet.paste(bg.convert("RGB"), (10 + c_idx * (tw + 10), 10 + r_idx * (th + 10)))
    qa_path = PREVIEW_DIR / "anim-qa.png"
    sheet.save(qa_path)
    print(f"Authored 8 animation frames & saved QA sheet: {qa_path}")


if __name__ == "__main__":
    main()

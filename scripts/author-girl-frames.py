#!/usr/bin/env python3
"""Author pixel-locked 2D animation frames from the master source portraits.

Generates clean, registration-locked RGBA source frames under assets/girl/sources/:
  - front_glint1.png, front_glint2.png : crisp anime diagonal lens glint sweep + sparkle
  - side_3q_halfblink.png              : smooth half-closed eyelid in-between
  - side_3q_blink.png                  : peaceful closed-eye blink (glasses preserved on top)
  - side_3q_glint.png                  : soft lens shimmer during idle
  - side_3q_wave0..5.png               : 6-frame seamless Wallpaper Engine continuous
                                         hair-breeze, ahoge-float & ribbon-flutter loop
                                         (face, eyes & glasses 100% locked!)

Also saves a zoomed visual QA sheet to assets/girl/art-preview/anim-qa.png.
"""
from __future__ import annotations

import math
from pathlib import Path
import numpy as np
from PIL import Image, ImageDraw, ImageFilter
from scipy.ndimage import gaussian_filter, map_coordinates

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


def lens_ring_mask(h: int, w: int, lenses: list[tuple[float, float, float, float, float]]) -> np.ndarray:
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


def add_glint_overlay(
    base_img: Image.Image,
    lenses: list[tuple[float, float, float, float, float]],
    sweep_phase: float,
    sparkle_pos: tuple[float, float] | None = None,
    sparkle_size: float = 28.0,
    intensity: float = 0.86,
) -> Image.Image:
    arr = np.asarray(base_img.convert("RGBA"), dtype=np.float32)
    h, w, _ = arr.shape
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)

    glint_alpha = np.zeros((h, w), dtype=np.float32)
    for (cx, cy, rx, ry, deg) in lenses:
        in_lens = lens_mask(h, w, cx, cy, rx * 0.92, ry * 0.88, deg)
        u = ((xx - cx) * 0.82 + (yy - cy) * 0.57) / max(rx, 1.0)
        band1 = np.exp(-((u - sweep_phase) / 0.22) ** 4)
        band2 = 0.65 * np.exp(-((u - (sweep_phase + 0.42)) / 0.09) ** 4)
        band = np.clip(band1 + band2, 0.0, 1.0) * intensity
        glint_alpha = np.maximum(glint_alpha, np.where(in_lens, band, 0.0))

    glint_rgb = np.array([255.0, 253.0, 244.0], dtype=np.float32)
    out = arr.copy()
    for c in range(3):
        out[:, :, c] = arr[:, :, c] * (1.0 - glint_alpha) + glint_rgb[c] * glint_alpha

    img_out = Image.fromarray(np.clip(out, 0, 255).astype(np.uint8), "RGBA")

    if sparkle_pos is not None:
        sx, sy = sparkle_pos
        star = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        d = ImageDraw.Draw(star)
        glow = Image.new("RGBA", (w, h), (0, 0, 0, 0))
        gd = ImageDraw.Draw(glow)
        gr = sparkle_size * 0.72
        gd.ellipse([sx - gr, sy - gr, sx + gr, sy + gr], fill=(255, 246, 200, 130))
        glow = glow.filter(ImageFilter.GaussianBlur(radius=sparkle_size * 0.28))
        img_out.alpha_composite(glow)
        r_big = sparkle_size
        r_mid = sparkle_size * 0.22
        pts = [
            (sx, sy - r_big), (sx + r_mid, sy - r_mid),
            (sx + r_big, sy), (sx + r_mid, sy + r_mid),
            (sx, sy + r_big), (sx - r_mid, sy + r_mid),
            (sx - r_big, sy), (sx - r_mid, sy - r_mid),
        ]
        d.polygon(pts, fill=(255, 255, 252, 245))
        img_out.alpha_composite(star)

    return img_out


def synthesize_side_eyes(base_img: Image.Image, left_mode: str, right_mode: str) -> Image.Image:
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
    is_gold_rim = (in_rim_ring | in_bridge) & (r > g * 1.04) & ((r - b) > 35) & ((g - b) > 22) & (r > 95) & (r < 235)

    eye_defs = [
        {
            "mode": left_mode,
            "x0": 284, "x1": 356,
            "y_top": 344, "y_bot": 394,
            "y_closed": 376, "arch": -4.0, "wing_l": -4.0, "wing_r": -1.0,
            "lash_w": 6.5, "crease_dy": -13.0,
        },
        {
            "mode": right_mode,
            "x0": 420, "x1": 518,
            "y_top": 329, "y_bot": 385,
            "y_closed": 365, "arch": -5.0, "wing_l": -2.0, "wing_r": -6.0,
            "lash_w": 7.8, "crease_dy": -15.0,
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
        x0, x1 = eye["x0"], eye["x1"]
        y_top, y_bot = eye["y_top"], eye["y_bot"]
        cx = 0.5 * (x0 + x1)
        rx = 0.5 * (x1 - x0)

        y_lid_curr = y_top + closure * (eye["y_closed"] - y_top)
        t = (xx - cx) / max(rx, 1.0)
        in_x = np.abs(t) <= 1.10
        y_socket_top = (y_top - 11.0) + 22.0 * (t ** 2)
        arch_amp = (1.0 - closure) * 14.0 + closure * eye["arch"]
        tilt_wing = np.where(t < 0, eye["wing_l"] * (-t), eye["wing_r"] * t) * closure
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

        steps = 44
        pts_top, pts_bot = [], []
        for i in range(steps + 1):
            ti = -1.00 + 2.00 * (i / steps)
            xi = cx + ti * rx
            arch_val = (1.0 - closure) * 14.0 + closure * eye["arch"]
            wing = (eye["wing_l"] * (-ti) if ti < 0 else eye["wing_r"] * ti) * closure
            yi = y_lid_curr - arch_val * (1.0 - ti * ti) + wing
            profile = max(0.14, math.sin(math.pi * (i / steps)) ** 0.72)
            half_t = eye["lash_w"] * 0.50 * profile
            pts_top.append((xi, yi - half_t))
            pts_bot.append((xi, yi + half_t))
        ed.polygon(pts_top + list(reversed(pts_bot)), fill=(48, 28, 26, 248))

        crease_pts = []
        for i in range(5, steps - 4):
            ti = -1.0 + 2.0 * (i / steps)
            xi = cx + ti * rx * 0.78
            yi = y_lid_curr + eye["crease_dy"] - 5.0 * (1.0 - ti * ti)
            crease_pts.append((xi, yi))
        ed.line(crease_pts, fill=(182, 134, 116, 125), width=2)

    lash_layer = lash_layer.filter(ImageFilter.GaussianBlur(radius=0.7))
    lash_arr = np.asarray(lash_layer, dtype=np.float32)
    la = np.where(is_gold_rim, (lash_arr[:, :, 3] / 255.0) * 0.12, lash_arr[:, :, 3] / 255.0)
    for c in range(3):
        out[:, :, c] = out[:, :, c] * (1.0 - la) + lash_arr[:, :, c] * la
    return Image.fromarray(np.clip(out, 0, 255).astype(np.uint8), "RGBA")


def build_wallpaper_breeze_masks(h: int, w: int) -> dict[str, np.ndarray]:
    """Smooth Wallpaper-Engine-style displacement weight maps for side_3q.png (864x1152).

    Strictly locks face, eyes, glasses, ear, neck, and shoulders so ONLY wispy
    hair curls, side locks, top ahoge, and ribbon bow tails flow in a gentle breeze.
    """
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)

    # 1. Face + glasses + neck + collar lock-out mask (0 inside face/torso core, 1 outside)
    face_r = np.sqrt(((xx - 418.0) / 145.0) ** 2 + ((yy - 405.0) / 155.0) ** 2)
    outside_face = np.clip((face_r - 0.88) / 0.38, 0.0, 1.0)
    # Also lock the left ear & hairpins area gently so hairpins don't wobble weirdly
    ear_r = np.sqrt(((xx - 555.0) / 72.0) ** 2 + ((yy - 320.0) / 95.0) ** 2)
    outside_ear = np.clip((ear_r - 0.72) / 0.45, 0.0, 1.0)
    # Lock collar & shoulders below y=555 (except ribbon bow tails)
    above_shoulders = np.clip((585.0 - yy) / 65.0, 0.0, 1.0)
    # Hair roots near crown top stay anchored; lower fluffy curls sway more freely
    curl_drop = np.clip((yy - 145.0) / 240.0, 0.0, 1.0)

    # Left wispy hair & bob curls (viewer's left)
    left_zone = np.clip((355.0 - xx) / 110.0, 0.0, 1.0)
    w_hair_left = left_zone * outside_face * above_shoulders * (0.28 + 0.72 * curl_drop)

    # Right fluffy bob curls (viewer's right, behind ear & lower tips)
    right_zone = np.clip((xx - 515.0) / 115.0, 0.0, 1.0)
    w_hair_right = right_zone * outside_face * (0.25 + 0.75 * outside_ear) * above_shoulders * (0.22 + 0.78 * curl_drop)

    # Lower fluffy hair fringe hanging under chin/cheeks
    fringe_band = np.clip((yy - 445.0) / 65.0, 0.0, 1.0) * np.clip((575.0 - yy) / 55.0, 0.0, 1.0)
    w_hair_fringe = fringe_band * outside_face * np.clip(1.0 - np.abs(xx - 430.0) / 280.0, 0.0, 1.0) * 0.65

    # Top free-standing ahoge (pivoting smoothly from root around (390, 96))
    crown_y = 95.0 + 0.0012 * ((xx - 430.0) ** 2)
    raw_ahoge = np.where((yy < crown_y) & (xx >= 230) & (xx <= 415), 1.0, 0.0).astype(np.float32)
    # Distance from ahoge root (390, 96) gives natural bending cantilever weight!
    dist_root = np.sqrt((xx - 390.0) ** 2 + (yy - 96.0) ** 2)
    w_ahoge = gaussian_filter(raw_ahoge, sigma=4.0) * np.clip((dist_root - 10.0) / 110.0, 0.0, 1.0)

    # Crimson ribbon bow tails flutter subtly below the knot
    ribbon_box = (
        np.clip((xx - 320.0) / 35.0, 0.0, 1.0)
        * np.clip((485.0 - xx) / 35.0, 0.0, 1.0)
        * np.clip((yy - 635.0) / 40.0, 0.0, 1.0)
        * np.clip((805.0 - yy) / 45.0, 0.0, 1.0)
    )
    w_ribbon = ribbon_box * np.clip((yy - 630.0) / 120.0, 0.0, 1.0)

    # Gentle chest/shoulders/book breathing mask (strictly below neck y > 590)
    w_breath = gaussian_filter(np.clip((yy - 590.0) / 90.0, 0.0, 1.0), sigma=10.0)

    return {
        "hair_l": gaussian_filter(w_hair_left, sigma=6.0),
        "hair_r": gaussian_filter(w_hair_right, sigma=6.0),
        "fringe": gaussian_filter(w_hair_fringe, sigma=6.0),
        "ahoge": w_ahoge,
        "ribbon": gaussian_filter(w_ribbon, sigma=5.0),
        "breath": w_breath,
    }


def synthesize_wallpaper_wave(base_img: Image.Image, masks: dict[str, np.ndarray], phase: float) -> Image.Image:
    """Warp side_3q.png using a smooth traveling sinusoidal breeze field (Wallpaper Engine feel)."""
    arr = np.asarray(base_img.convert("RGBA"), dtype=np.float32)
    h, w, _ = arr.shape
    yy, xx = np.mgrid[0:h, 0:w].astype(np.float32)

    # Premultiply RGB by alpha before bicubic interpolation so transparent edges stay spotless
    alpha = arr[:, :, 3] / 255.0
    pre = arr.copy()
    pre[:, :, :3] *= alpha[:, :, None]

    # Traveling vertical breeze waves along the hair curls (amplitude tuned to ~10-14px so it ripples
    # visibly & smoothly across 2x2 quadrant subpixels without distorting facial features!)
    wave_l = np.sin(phase - yy / 92.0)
    wave_l_v = np.cos(phase - yy / 92.0)
    wave_r = np.sin(phase - yy / 96.0 + 0.85)
    wave_r_v = np.cos(phase - yy / 96.0 + 0.85)
    wave_ahoge = np.sin(phase + 0.45)
    wave_ribbon = np.sin(phase - yy / 70.0 + 1.4)

    dx = (
        masks["hair_l"] * (6.2 * wave_l)
        + masks["hair_r"] * (5.8 * wave_r)
        + masks["fringe"] * (4.0 * wave_l)
        + masks["ahoge"] * (8.5 * wave_ahoge)
        + masks["ribbon"] * (3.5 * wave_ribbon)
    )
    dy = (
        masks["hair_l"] * (2.0 * wave_l_v)
        + masks["hair_r"] * (1.8 * wave_r_v)
        + masks["fringe"] * (1.4 * wave_l_v)
        + masks["ahoge"] * (-3.2 * np.cos(phase + 0.45))
        + masks["ribbon"] * (1.2 * np.cos(phase - yy / 70.0 + 1.4))
        + masks["breath"] * (-2.6 * np.sin(phase))
    )

    # Inverse warp: sample source at (yy - dy, xx - dx)
    sample_y = np.clip(yy - dy, 0.0, h - 1.0)
    sample_x = np.clip(xx - dx, 0.0, w - 1.0)

    warped = np.empty_like(pre)
    for c in range(4):
        warped[:, :, c] = map_coordinates(pre[:, :, c], [sample_y, sample_x], order=1, mode="constant", cval=0.0)

    wa = np.clip(warped[:, :, 3], 0.0, 255.0)
    wa_f = wa / 255.0
    rgb = np.where(wa_f[:, :, None] > 0.02, warped[:, :, :3] / np.maximum(wa_f[:, :, None], 0.02), 0.0)
    out = np.dstack([np.clip(rgb, 0.0, 255.0), wa]).astype(np.uint8)
    return Image.fromarray(out, "RGBA")


def main() -> None:
    PREVIEW_DIR.mkdir(parents=True, exist_ok=True)

    front_push = Image.open(SRC_DIR / "front_push.png").convert("RGBA")
    side_3q = Image.open(SRC_DIR / "side_3q.png").convert("RGBA")

    # 1. Front push glasses 3-frame Kyoto-Animation diagonal lens glint sweep!
    front_lenses = [(376.0, 434.0, 46.0, 24.0, 0.0), (506.0, 434.0, 46.0, 24.0, 0.0)]
    g1 = add_glint_overlay(front_push, front_lenses, sweep_phase=-0.52, sparkle_pos=(334.0, 422.0), sparkle_size=22.0, intensity=0.78)
    g2 = add_glint_overlay(front_push, front_lenses, sweep_phase=0.02, sparkle_pos=(442.0, 426.0), sparkle_size=28.0, intensity=0.92)
    g3 = add_glint_overlay(front_push, front_lenses, sweep_phase=0.46, sparkle_pos=(548.0, 420.0), sparkle_size=34.0, intensity=0.88)
    g1.save(SRC_DIR / "front_glint1.png")
    g2.save(SRC_DIR / "front_glint2.png")
    g3.save(SRC_DIR / "front_glint3.png")

    # 2. Side 3/4 blink + soft lens shimmer
    hb = synthesize_side_eyes(side_3q, "half", "half")
    bl = synthesize_side_eyes(side_3q, "blink", "blink")
    hb.save(SRC_DIR / "side_3q_halfblink.png")
    bl.save(SRC_DIR / "side_3q_blink.png")

    side_lenses = [(314.0, 404.0, 41.0, 25.0, -5.0), (439.0, 391.0, 47.0, 26.0, -6.0)]
    sglint = add_glint_overlay(side_3q, side_lenses, sweep_phase=0.12, sparkle_pos=(482.0, 376.0), sparkle_size=22.0, intensity=0.72)
    sglint.save(SRC_DIR / "side_3q_glint.png")

    # 3. 8-frame seamless Wallpaper Engine continuous gentle breeze + subtle breathing loop!
    h, w = side_3q.size[1], side_3q.size[0]
    masks = build_wallpaper_breeze_masks(h, w)
    waves: list[Image.Image] = []
    for k in range(8):
        phase = 2.0 * math.pi * (k / 8.0)
        wf = synthesize_wallpaper_wave(side_3q, masks, phase)
        wf.save(SRC_DIR / f"side_3q_wave{k}.png")
        waves.append(wf)

    # 4. Build QA sheet showing wave0 vs wave4 + difference heatmap
    w0_arr = np.asarray(waves[0], dtype=np.float32)
    w4_arr = np.asarray(waves[4], dtype=np.float32)
    diff_vis = np.clip(np.abs(w4_arr[:, :, :3] - w0_arr[:, :, :3]).mean(axis=2) * 7.0, 0, 255).astype(np.uint8)
    heat = Image.fromarray(np.dstack([diff_vis, (diff_vis * 0.6).astype(np.uint8), np.zeros_like(diff_vis)]), "RGB")

    tw, th = 320, 340
    sheet = Image.new("RGB", (3 * tw + 40, th + 20), (16, 18, 24))
    box = (80, 0, 780, 740)
    for i, im in enumerate([waves[0], waves[4], heat]):
        c = im.crop(box).resize((tw, th), Image.Resampling.LANCZOS)
        if c.mode == "RGBA":
            bg = Image.new("RGBA", (tw, th), (20, 22, 28, 255))
            bg.alpha_composite(c)
            c = bg.convert("RGB")
        sheet.paste(c, (10 + i * (tw + 10), 10))
    qa_path = PREVIEW_DIR / "breeze-qa.png"
    sheet.save(qa_path)
    print(f"Authored 3-frame lens glint + 8-frame Wallpaper Engine breeze & saved QA: {qa_path}")


if __name__ == "__main__":
    main()

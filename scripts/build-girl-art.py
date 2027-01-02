#!/usr/bin/env python3
"""Fast vectorized 2D TUI art asset compiler for the /girl bookworm character.

Reads assets/girl/manifest.json + assets/girl/sources/*.png, cleans isolated
alpha speckles, aligns every pose via (anchor, unit), exports editable PNGs
under assets/girl/frames/<crop>/<pose>.png, encodes both 2x2 Quadrant and 1x2
Half-Block ANSI grids in perceptual OKLab space, and writes:
  - assets/girl/compiled-preview.json.gz
  - assets/girl/art-preview/contact-sheet.png
"""
from __future__ import annotations

from collections import deque
import gzip
import json
from pathlib import Path
import shutil
import time
import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
ASSET_DIR = ROOT / "assets" / "girl"
MANIFEST_PATH = ASSET_DIR / "manifest.json"
FRAMES_DIR = ASSET_DIR / "frames"
PREVIEW_DIR = ASSET_DIR / "art-preview"
COMPILED_PATH = ASSET_DIR / "compiled-preview.json.gz"

QUAD_CHARS = [
    " ", "▘", "▝", "▀",
    "▖", "▌", "▞", "▛",
    "▗", "▚", "▐", "▜",
    "▄", "▙", "▟", "█",
]

# Precomputed 7 non-trivial bipartitions of the 4 subpixels (TL, TR, BL, BR)
PART_MASKS = np.array([1, 2, 3, 4, 5, 6, 7], dtype=np.int32)
PART_FG_W = np.array([[(m >> i) & 1 for i in range(4)] for m in PART_MASKS], dtype=np.float32)  # (7, 4)
PART_BG_W = 1.0 - PART_FG_W
PART_FG_N = PART_FG_W.sum(axis=1, keepdims=True)  # (7, 1)
PART_BG_N = PART_BG_W.sum(axis=1, keepdims=True)  # (7, 1)


def srgb_to_oklab(rgb: np.ndarray) -> np.ndarray:
    lin = np.where(rgb <= 0.04045, rgb / 12.92, ((rgb + 0.055) / 1.055) ** 2.4)
    r, g, b = lin[..., 0], lin[..., 1], lin[..., 2]
    l = 0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b
    m = 0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b
    s = 0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b
    l_ = np.cbrt(np.maximum(l, 0.0))
    m_ = np.cbrt(np.maximum(m, 0.0))
    s_ = np.cbrt(np.maximum(s, 0.0))
    L = 0.2104542553 * l_ + 0.7936177850 * m_ - 0.0040720468 * s_
    a = 1.9779984951 * l_ - 2.4285922050 * m_ + 0.4505937099 * s_
    b_ = 0.0259040371 * l_ + 0.7827717662 * m_ - 0.8086757660 * s_
    return np.stack([L, a, b_], axis=-1)


def despeckle_mask(mask: np.ndarray, min_pixels: int) -> np.ndarray:
    """Remove tiny disconnected alpha islands (8-connected) so stray specks never float."""
    if min_pixels <= 1:
        return mask
    h, w = mask.shape
    seen = np.zeros((h, w), dtype=bool)
    out = mask.copy()
    for y in range(h):
        for x in range(w):
            if mask[y, x] and not seen[y, x]:
                q = deque([(y, x)])
                seen[y, x] = True
                pts = []
                while q:
                    cy, cx = q.popleft()
                    pts.append((cy, cx))
                    for dy in (-1, 0, 1):
                        for dx in (-1, 0, 1):
                            if dy == 0 and dx == 0:
                                continue
                            ny, nx = cy + dy, cx + dx
                            if 0 <= ny < h and 0 <= nx < w and mask[ny, nx] and not seen[ny, nx]:
                                seen[ny, nx] = True
                                q.append((ny, nx))
                if len(pts) < min_pixels:
                    for py, px in pts:
                        out[py, px] = False
    return out


def aligned_crop(img: Image.Image, anchor: tuple[float, float], unit: float, crop_cfg: dict) -> Image.Image:
    ax, ay = anchor
    x0 = int(round(ax - crop_cfg["halfWidth"] * unit))
    x1 = int(round(ax + crop_cfg["halfWidth"] * unit))
    y0 = int(round(ay + crop_cfg["top"] * unit))
    y1 = int(round(ay + crop_cfg["bottom"] * unit))
    cw, ch = x1 - x0, y1 - y0
    canvas = Image.new("RGBA", (cw, ch), (0, 0, 0, 0))
    w, h = img.size
    sx0, sy0 = max(0, x0), max(0, y0)
    sx1, sy1 = min(w, x1), min(h, y1)
    if sx1 > sx0 and sy1 > sy0:
        canvas.paste(img.crop((sx0, sy0, sx1, sy1)), (sx0 - x0, sy0 - y0))
    return canvas


def anime_downsample(
    img: Image.Image, target_w: int, target_h: int, sat_boost: float, alpha_thresh: float, despeckle: int
) -> Image.Image:
    arr = np.asarray(img.convert("RGBA"), dtype=np.float32)
    alpha = arr[:, :, 3:4] / 255.0
    pre = np.concatenate([arr[:, :, :3] * alpha, arr[:, :, 3:4]], axis=2)
    small = Image.fromarray(np.clip(pre, 0, 255).astype(np.uint8), "RGBA").resize(
        (target_w, target_h), Image.Resampling.LANCZOS
    )
    s_arr = np.asarray(small, dtype=np.float32)
    sa = s_arr[:, :, 3:4] / 255.0
    rgb = np.where(sa > 0.05, s_arr[:, :, :3] / np.maximum(sa, 0.05), 0.0)
    mask = despeckle_mask(sa[:, :, 0] >= alpha_thresh, despeckle)
    gray = 0.299 * rgb[:, :, 0] + 0.587 * rgb[:, :, 1] + 0.114 * rgb[:, :, 2]
    rgb = gray[:, :, None] + (rgb - gray[:, :, None]) * sat_boost
    out = np.zeros((target_h, target_w, 4), dtype=np.uint8)
    out[:, :, :3] = np.clip(rgb, 0, 255).astype(np.uint8)
    out[:, :, 3] = np.where(mask, 255, 0).astype(np.uint8)
    return Image.fromarray(out, "RGBA")


def encode_quadrant_ansi(img_2x: Image.Image):
    """Vectorized OKLab 2x2 optimal quadrant solver -> (ansi_lines, mask_arr, fg_arr, bg_arr, bg_valid)."""
    arr = np.asarray(img_2x.convert("RGBA"), dtype=np.float32)
    H, W, _ = arr.shape
    rows, cols = H // 2, W // 2

    # Reshape into (rows, cols, 4, 3) for [TL, TR, BL, BR]
    rgb4 = np.stack([
        arr[0::2, 0::2, :3],
        arr[0::2, 1::2, :3],
        arr[1::2, 0::2, :3],
        arr[1::2, 1::2, :3],
    ], axis=2)
    vis4 = np.stack([
        arr[0::2, 0::2, 3] >= 128,
        arr[0::2, 1::2, 3] >= 128,
        arr[1::2, 0::2, 3] >= 128,
        arr[1::2, 1::2, 3] >= 128,
    ], axis=2)
    lab4 = srgb_to_oklab(rgb4 / 255.0)

    n_vis = vis4.sum(axis=2)  # (rows, cols)
    vis_mask = (
        vis4[:, :, 0].astype(np.int32)
        | (vis4[:, :, 1].astype(np.int32) << 1)
        | (vis4[:, :, 2].astype(np.int32) << 2)
        | (vis4[:, :, 3].astype(np.int32) << 3)
    )

    # Vectorized error for all 7 partitions across all cells:
    # lab4: (R, C, 4, 3), PART_FG_W: (7, 4) -> means: (R, C, 7, 3)
    fg_mean = np.einsum("rcik,pi->rcpk", lab4, PART_FG_W) / PART_FG_N[None, None, :, :]
    bg_mean = np.einsum("rcik,pi->rcpk", lab4, PART_BG_W) / PART_BG_N[None, None, :, :]

    diff_fg = lab4[:, :, None, :, :] - fg_mean[:, :, :, None, :]  # (R, C, 7, 4, 3)
    diff_bg = lab4[:, :, None, :, :] - bg_mean[:, :, :, None, :]
    err = (
        np.sum((diff_fg ** 2) * PART_FG_W[None, None, :, :, None], axis=(3, 4))
        + np.sum((diff_bg ** 2) * PART_BG_W[None, None, :, :, None], axis=(3, 4))
    )  # (R, C, 7)

    best_p = np.argmin(err, axis=2)  # (R, C) in 0..6
    best_fg_w = PART_FG_W[best_p]    # (R, C, 4)
    best_bg_w = PART_BG_W[best_p]

    opaque_fg_rgb = np.round(
        np.sum(rgb4 * best_fg_w[:, :, :, None], axis=2) / np.sum(best_fg_w, axis=2, keepdims=True)
    ).astype(np.int32)
    opaque_bg_rgb = np.round(
        np.sum(rgb4 * best_bg_w[:, :, :, None], axis=2) / np.sum(best_bg_w, axis=2, keepdims=True)
    ).astype(np.int32)

    # Partial cells (1..3 visible): bg transparent, fg = mean of visible subpixels
    vis_f = vis4.astype(np.float32)
    partial_fg_rgb = np.round(
        np.sum(rgb4 * vis_f[:, :, :, None], axis=2) / np.maximum(n_vis[:, :, None], 1)
    ).astype(np.int32)

    is_opaque = n_vis == 4
    is_partial = (n_vis > 0) & (n_vis < 4)

    mask_out = np.where(is_opaque, PART_MASKS[best_p], np.where(is_partial, vis_mask, 0))
    fg_out = np.where(is_opaque[:, :, None], opaque_fg_rgb, partial_fg_rgb)
    bg_out = opaque_bg_rgb
    fg_valid = n_vis > 0
    bg_valid = is_opaque

    lines: list[str] = []
    for r in range(rows):
        parts: list[str] = []
        last_fg = None
        last_bg = "INIT"
        for c in range(cols):
            m = int(mask_out[r, c])
            fg = (int(fg_out[r, c, 0]), int(fg_out[r, c, 1]), int(fg_out[r, c, 2])) if fg_valid[r, c] else None
            bg = (int(bg_out[r, c, 0]), int(bg_out[r, c, 1]), int(bg_out[r, c, 2])) if bg_valid[r, c] else None
            codes: list[str] = []
            if fg != last_fg:
                codes.append("39" if fg is None else f"38;2;{fg[0]};{fg[1]};{fg[2]}")
                last_fg = fg
            if bg != last_bg:
                codes.append("49" if bg is None else f"48;2;{bg[0]};{bg[1]};{bg[2]}")
                last_bg = bg
            if codes:
                parts.append(f"\x1b[{';'.join(codes)}m")
            parts.append(QUAD_CHARS[m])
        parts.append("\x1b[39;49m")
        lines.append("".join(parts))

    return lines, mask_out, fg_out, bg_out, fg_valid, bg_valid


def encode_halfblock_ansi(img_1x: Image.Image) -> list[str]:
    arr = np.asarray(img_1x.convert("RGBA"))
    H, W, _ = arr.shape
    lines: list[str] = []
    for r in range(H // 2):
        parts: list[str] = []
        last_fg = None
        last_bg = "INIT"
        for c in range(W):
            t_vis = bool(arr[2 * r, c, 3] >= 128)
            b_vis = bool(arr[2 * r + 1, c, 3] >= 128)
            if not t_vis and not b_vis:
                ch, fg, bg = " ", None, None
            elif t_vis and not b_vis:
                t = arr[2 * r, c, :3]
                ch, fg, bg = "▀", (int(t[0]), int(t[1]), int(t[2])), None
            elif not t_vis and b_vis:
                b = arr[2 * r + 1, c, :3]
                ch, fg, bg = "▄", (int(b[0]), int(b[1]), int(b[2])), None
            else:
                t = arr[2 * r, c, :3]
                b = arr[2 * r + 1, c, :3]
                ch = "▀"
                fg = (int(t[0]), int(t[1]), int(t[2]))
                bg = (int(b[0]), int(b[1]), int(b[2]))
            codes: list[str] = []
            if fg != last_fg:
                codes.append("39" if fg is None else f"38;2;{fg[0]};{fg[1]};{fg[2]}")
                last_fg = fg
            if bg != last_bg:
                codes.append("49" if bg is None else f"48;2;{bg[0]};{bg[1]};{bg[2]}")
                last_bg = bg
            if codes:
                parts.append(f"\x1b[{';'.join(codes)}m")
            parts.append(ch)
        parts.append("\x1b[39;49m")
        lines.append("".join(parts))
    return lines


def render_quad_image(mask_out, fg_out, bg_out, fg_valid, bg_valid, cell_w=6, cell_h=12, bg_rgb=(16, 18, 22)) -> Image.Image:
    rows, cols = mask_out.shape
    bg_arr = np.array(bg_rgb, dtype=np.uint8)
    fg_c = np.where(fg_valid[:, :, None], fg_out.astype(np.uint8), bg_arr)
    bg_c = np.where(bg_valid[:, :, None], bg_out.astype(np.uint8), bg_arr)

    tl = np.where((mask_out & 1)[:, :, None] != 0, fg_c, bg_c)
    tr = np.where((mask_out & 2)[:, :, None] != 0, fg_c, bg_c)
    bl = np.where((mask_out & 4)[:, :, None] != 0, fg_c, bg_c)
    br = np.where((mask_out & 8)[:, :, None] != 0, fg_c, bg_c)

    sub = np.zeros((rows * 2, cols * 2, 3), dtype=np.uint8)
    sub[0::2, 0::2] = tl
    sub[0::2, 1::2] = tr
    sub[1::2, 0::2] = bl
    sub[1::2, 1::2] = br
    return Image.fromarray(sub, "RGB").resize((cols * cell_w, rows * cell_h), Image.Resampling.NEAREST)


def main() -> None:
    t0 = time.perf_counter()
    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    sat = float(manifest["render"]["saturationBoost"])
    alpha_thresh = float(manifest["render"]["alphaThreshold"])
    despeckle = int(manifest["render"].get("despeckleMinPixels", 3))

    PREVIEW_DIR.mkdir(parents=True, exist_ok=True)
    if FRAMES_DIR.exists():
        shutil.rmtree(FRAMES_DIR)
    FRAMES_DIR.mkdir(parents=True, exist_ok=True)

    sources: dict[str, Image.Image] = {}
    for pose_id, pcfg in manifest["poses"].items():
        sources[pose_id] = Image.open(ASSET_DIR / pcfg["source"]).convert("RGBA")

    compiled = {
        "stage": manifest["stage"],
        "poses": {k: {"label": v["label"]} for k, v in manifest["poses"].items()},
        "crops": {k: {"label": v["label"]} for k, v in manifest["crops"].items()},
        "tiers": {k: {"label": v["label"], "rows": v["rows"]} for k, v in manifest["tiers"].items()},
        "art": {},
    }

    sheet_tiles: list[list[Image.Image]] = []
    preview_tier = "xl" if "xl" in manifest["tiers"] else list(manifest["tiers"].keys())[-1]

    for crop_id, ccfg in manifest["crops"].items():
        crop_aspect = (2.0 * ccfg["halfWidth"]) / (ccfg["bottom"] - ccfg["top"])
        crop_dir = FRAMES_DIR / crop_id
        crop_dir.mkdir(parents=True, exist_ok=True)
        compiled["art"][crop_id] = {}

        cropped_by_pose: dict[str, Image.Image] = {}
        for pose_id, pcfg in manifest["poses"].items():
            cropped = aligned_crop(sources[pose_id], tuple(pcfg["anchor"]), float(pcfg["unit"]), ccfg)
            cropped.save(crop_dir / f"{pose_id}.png")
            cropped_by_pose[pose_id] = cropped

        row_tiles: list[Image.Image] = []
        for tier_id, tcfg in manifest["tiers"].items():
            rows = int(tcfg["rows"])
            cols = max(16, int(round(rows * 2 * crop_aspect)))
            if cols % 2:
                cols += 1
            compiled["art"][crop_id][tier_id] = {
                "cols": cols,
                "rows": rows,
                "quad": {},
                "half": {},
            }
            for pose_id, cropped in cropped_by_pose.items():
                img_half = anime_downsample(cropped, cols, rows * 2, sat, alpha_thresh, despeckle)
                img_quad = anime_downsample(cropped, cols * 2, rows * 2, sat, alpha_thresh, despeckle)
                compiled["art"][crop_id][tier_id]["half"][pose_id] = encode_halfblock_ansi(img_half)
                q_lines, m_out, fg_out, bg_out, fg_v, bg_v = encode_quadrant_ansi(img_quad)
                compiled["art"][crop_id][tier_id]["quad"][pose_id] = q_lines
                if tier_id == preview_tier:
                    row_tiles.append(render_quad_image(m_out, fg_out, bg_out, fg_v, bg_v, cell_w=6, cell_h=12))
        sheet_tiles.append(row_tiles)

    COMPILED_PATH.write_bytes(gzip.compress(json.dumps(compiled, ensure_ascii=False).encode("utf-8"), compresslevel=9))

    pad = 16
    max_w = max(im.width for row in sheet_tiles for im in row)
    row_h = max(im.height for row in sheet_tiles for im in row)
    sheet_w = pad + len(manifest["poses"]) * (max_w + pad)
    sheet_h = pad + len(sheet_tiles) * (row_h + pad)
    sheet = Image.new("RGB", (sheet_w, sheet_h), (12, 14, 18))
    for r, row in enumerate(sheet_tiles):
        for c, im in enumerate(row):
            ox = pad + c * (max_w + pad) + (max_w - im.width) // 2
            oy = pad + r * (row_h + pad) + (row_h - im.height) // 2
            sheet.paste(im, (ox, oy))
    sheet_path = PREVIEW_DIR / "contact-sheet.png"
    sheet.save(sheet_path)

    dt = time.perf_counter() - t0
    size_kb = COMPILED_PATH.stat().st_size / 1024
    print(f"Built {COMPILED_PATH.relative_to(ROOT)} ({size_kb:.1f} KB) in {dt:.2f}s")
    print(f"Saved {sheet_path.relative_to(ROOT)} ({sheet.size[0]}x{sheet.size[1]})")
    for crop_id, tiers in compiled["art"].items():
        dims = ", ".join(f"{t}:{v['cols']}x{v['rows']}" for t, v in tiers.items())
        print(f"  crop={crop_id:4s} -> {dims}")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Fast vectorized 2D TUI art asset compiler for the /girl bookworm character.

Reads assets/girl/manifest.json + assets/girl/sources/*.png and produces:
  1. assets/girl/frames/<crop>/<frame>.png   (aligned editable sprite frames)
  2. assets/girl/compiled-preview.json.gz    (full truecolor quad+half for scripts/girl-preview.ts)
  3. extension/src/omp-tabs-girl-art.ts      (compact palette-indexed + sparse-diff quadrant runtime data)
  4. assets/girl/art-preview/contact-sheet.png (visual QA sheet of runtime frames)
"""
from __future__ import annotations

import base64
from collections import deque
import gzip
import json
from pathlib import Path
import shutil
import time
import zlib
import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
ASSET_DIR = ROOT / "assets" / "girl"
MANIFEST_PATH = ASSET_DIR / "manifest.json"
FRAMES_DIR = ASSET_DIR / "frames"
PREVIEW_DIR = ASSET_DIR / "art-preview"
COMPILED_PREVIEW_PATH = ASSET_DIR / "compiled-preview.json.gz"
RUNTIME_TS_PATH = ROOT / "extension" / "src" / "omp-tabs-girl-art.ts"
GO_EMBED_PATH = ROOT / "cmd" / "omp-tabs" / "girl_art.json.gz"

QUAD_CHARS = [
    " ", "▘", "▝", "▀",
    "▖", "▌", "▞", "▛",
    "▗", "▚", "▐", "▜",
    "▄", "▙", "▟", "█",
]

PART_MASKS = np.array([1, 2, 3, 4, 5, 6, 7], dtype=np.int32)
PART_FG_W = np.array([[(m >> i) & 1 for i in range(4)] for m in PART_MASKS], dtype=np.float32)
PART_BG_W = 1.0 - PART_FG_W
PART_FG_N = PART_FG_W.sum(axis=1, keepdims=True)
PART_BG_N = PART_BG_W.sum(axis=1, keepdims=True)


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


def oklab_to_srgb(lab: np.ndarray) -> np.ndarray:
    L, a, b_ = lab[..., 0], lab[..., 1], lab[..., 2]
    l_ = L + 0.3963377774 * a + 0.2158037573 * b_
    m_ = L - 0.1055613458 * a - 0.0638541728 * b_
    s_ = L - 0.0894841775 * a - 1.2914855480 * b_
    l = l_ ** 3
    m = m_ ** 3
    s = s_ ** 3
    r = +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s
    g = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s
    b = -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s
    lin = np.clip(np.stack([r, g, b], axis=-1), 0.0, 1.0)
    return np.where(lin <= 0.0031308, 12.92 * lin, 1.055 * (lin ** (1.0 / 2.4)) - 0.055)


def compute_oklab_stats(img: Image.Image) -> tuple[np.ndarray, np.ndarray]:
    arr = np.asarray(img.convert("RGBA"), dtype=np.float32)
    vis = arr[:, :, 3] >= 180
    lab = srgb_to_oklab(arr[vis, :3] / 255.0)
    return lab.mean(axis=0), np.maximum(lab.std(axis=0), 1e-4)


def harmonize_oklab_color(
    img: Image.Image, target_mean: np.ndarray, target_std: np.ndarray, strength: float
) -> Image.Image:
    """Gently align a frame's exposure and color temperature to the anchor frame in OKLab."""
    if strength <= 0.0:
        return img
    arr = np.asarray(img.convert("RGBA"), dtype=np.float32)
    vis = arr[:, :, 3] >= 20
    if not np.any(vis):
        return img
    src_mean, src_std = compute_oklab_stats(img)
    lab = srgb_to_oklab(arr[:, :, :3] / 255.0)
    # Match chroma shift & lightness mean/contrast softly so frames never pop in color temperature
    scale = np.array([
        1.0 + strength * 0.65 * ((target_std[0] / src_std[0]) - 1.0),
        1.0 + strength * 0.50 * ((target_std[1] / src_std[1]) - 1.0),
        1.0 + strength * 0.50 * ((target_std[2] / src_std[2]) - 1.0),
    ], dtype=np.float32)
    shift = strength * (target_mean - src_mean)
    adj = (lab - src_mean[None, None, :]) * scale[None, None, :] + src_mean[None, None, :] + shift[None, None, :]
    adj[:, :, 0] = np.clip(adj[:, :, 0], 0.0, 1.0)
    rgb = np.clip(oklab_to_srgb(adj) * 255.0, 0.0, 255.0)
    out = arr.copy()
    out[vis, :3] = rgb[vis]
    return Image.fromarray(out.astype(np.uint8), "RGBA")


def despeckle_mask(mask: np.ndarray, min_pixels: int) -> np.ndarray:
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


def solve_quadrant_cells(img_2x: Image.Image):
    """Vectorized OKLab 2x2 optimal quadrant solver -> (mask, fg_rgb, bg_rgb, fg_valid, bg_valid)."""
    arr = np.asarray(img_2x.convert("RGBA"), dtype=np.float32)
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
    n_vis = vis4.sum(axis=2)
    vis_mask = (
        vis4[:, :, 0].astype(np.int32)
        | (vis4[:, :, 1].astype(np.int32) << 1)
        | (vis4[:, :, 2].astype(np.int32) << 2)
        | (vis4[:, :, 3].astype(np.int32) << 3)
    )

    fg_mean = np.einsum("rcik,pi->rcpk", lab4, PART_FG_W) / PART_FG_N[None, None, :, :]
    bg_mean = np.einsum("rcik,pi->rcpk", lab4, PART_BG_W) / PART_BG_N[None, None, :, :]
    diff_fg = lab4[:, :, None, :, :] - fg_mean[:, :, :, None, :]
    diff_bg = lab4[:, :, None, :, :] - bg_mean[:, :, :, None, :]
    err = (
        np.sum((diff_fg ** 2) * PART_FG_W[None, None, :, :, None], axis=(3, 4))
        + np.sum((diff_bg ** 2) * PART_BG_W[None, None, :, :, None], axis=(3, 4))
    )

    best_p = np.argmin(err, axis=2)
    best_fg_w = PART_FG_W[best_p]
    best_bg_w = PART_BG_W[best_p]

    opaque_fg_rgb = np.round(
        np.sum(rgb4 * best_fg_w[:, :, :, None], axis=2) / np.sum(best_fg_w, axis=2, keepdims=True)
    ).astype(np.int32)
    opaque_bg_rgb = np.round(
        np.sum(rgb4 * best_bg_w[:, :, :, None], axis=2) / np.sum(best_bg_w, axis=2, keepdims=True)
    ).astype(np.int32)
    vis_f = vis4.astype(np.float32)
    partial_fg_rgb = np.round(
        np.sum(rgb4 * vis_f[:, :, :, None], axis=2) / np.maximum(n_vis[:, :, None], 1)
    ).astype(np.int32)

    is_opaque = n_vis == 4
    is_partial = (n_vis > 0) & (n_vis < 4)

    mask_out = np.where(is_opaque, PART_MASKS[best_p], np.where(is_partial, vis_mask, 0)).astype(np.uint8)
    fg_out = np.where(is_opaque[:, :, None], opaque_fg_rgb, partial_fg_rgb).astype(np.uint8)
    bg_out = opaque_bg_rgb.astype(np.uint8)
    fg_valid = n_vis > 0
    bg_valid = is_opaque
    return mask_out, fg_out, bg_out, fg_valid, bg_valid


def quad_cells_to_ansi(mask_out, fg_out, bg_out, fg_valid, bg_valid) -> list[str]:
    rows, cols = mask_out.shape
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
    return lines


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


def build_oklab_palette(rgb_samples: np.ndarray, k: int) -> np.ndarray:
    """Fast deterministic k-means palette in OKLab space with reserved anime anchor colors."""
    # Reserve key anime highlight/feature anchors so they never wash out
    anchors = np.array([
        [255, 255, 250],  # glint pure warm white
        [244, 214, 128],  # bright gold glasses / hairpin
        [198, 158, 76],   # mid gold rim
        [176, 192, 92],   # olive-green iris bright
        [136, 154, 68],   # olive-green iris mid
        [168, 52, 66],    # crimson ribbon bright
        [124, 34, 46],    # crimson ribbon dark
        [36, 20, 20],     # crisp lash dark
    ], dtype=np.uint8)

    rng = np.random.default_rng(1729)
    uniq = np.unique(rgb_samples.reshape(-1, 3), axis=0)
    if len(uniq) <= k:
        return uniq

    # Subsample up to 16000 pixels for fast k-means
    pts = rgb_samples.reshape(-1, 3)
    if len(pts) > 16000:
        idx = rng.choice(len(pts), size=16000, replace=False)
        pts = pts[idx]
    pts_lab = srgb_to_oklab(pts.astype(np.float32) / 255.0)

    n_free = k - len(anchors)
    init_idx = rng.choice(len(pts), size=n_free, replace=False)
    centers_lab = np.vstack([
        srgb_to_oklab(anchors.astype(np.float32) / 255.0),
        pts_lab[init_idx],
    ])
    centers_rgb = np.vstack([anchors.astype(np.float32), pts[init_idx].astype(np.float32)])

    # 12 iterations of mini k-means in OKLab (keeping anchors fixed!)
    for _ in range(12):
        # Compute squared distances in chunks to keep memory small
        dists = np.sum((pts_lab[:, None, :] - centers_lab[None, :, :]) ** 2, axis=2)
        labels = np.argmin(dists, axis=1)
        for ci in range(len(anchors), k):
            m = labels == ci
            if np.any(m):
                centers_lab[ci] = pts_lab[m].mean(axis=0)
                centers_rgb[ci] = pts[m].mean(axis=0)

    return np.clip(np.round(centers_rgb), 0, 255).astype(np.uint8)


def quantize_to_palette(rgb_arr: np.ndarray, valid_mask: np.ndarray, pal_lab: np.ndarray) -> np.ndarray:
    """Map (R, C, 3) uint8 RGB array to nearest OKLab palette index (255 = transparent)."""
    h, w, _ = rgb_arr.shape
    out = np.full((h, w), 255, dtype=np.uint8)
    ys, xs = np.where(valid_mask)
    if len(ys) == 0:
        return out
    pts_lab = srgb_to_oklab(rgb_arr[ys, xs].astype(np.float32) / 255.0)
    # Chunked nearest neighbor
    best = np.empty(len(ys), dtype=np.uint8)
    chunk = 2048
    for i in range(0, len(ys), chunk):
        sub = pts_lab[i:i + chunk]
        d = np.sum((sub[:, None, :] - pal_lab[None, :, :]) ** 2, axis=2)
        best[i:i + chunk] = np.argmin(d, axis=1).astype(np.uint8)
    out[ys, xs] = best
    return out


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


def encode_ts_blob(obj: dict) -> list[str]:
    raw = json.dumps(obj, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
    b64 = base64.b64encode(zlib.compress(raw, level=9)).decode("ascii")
    return [b64[i:i + 100] for i in range(0, len(b64), 100)]


def main() -> None:
    t0 = time.perf_counter()
    manifest = json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))
    sat = float(manifest["render"]["saturationBoost"])
    alpha_thresh = float(manifest["render"]["alphaThreshold"])
    despeckle = int(manifest["render"].get("despeckleMinPixels", 3))
    pal_k = int(manifest["render"].get("runtimePaletteColors", 128))
    runtime_crop = manifest["render"].get("runtimeCrop", "mid")

    PREVIEW_DIR.mkdir(parents=True, exist_ok=True)
    if FRAMES_DIR.exists():
        shutil.rmtree(FRAMES_DIR)
    FRAMES_DIR.mkdir(parents=True, exist_ok=True)

    sources: dict[str, Image.Image] = {}
    for frame_id, fcfg in manifest["frames"].items():
        sources[frame_id] = Image.open(ASSET_DIR / fcfg["source"]).convert("RGBA")

    color_anchor = manifest["render"].get("colorAnchorFrame")
    color_strength = float(manifest["render"].get("colorMatchStrength", 0.0))

    key_poses = [fid for fid, fcfg in manifest["frames"].items() if fcfg.get("keyPose")]

    compiled_preview = {
        "stage": manifest["stage"],
        "entrance": manifest["entrance"],
        "ambient": manifest.get("ambient", {"frames": ["side_3q"], "stepMs": 220}),
        "idle": manifest["idle"],
        "keyPoses": key_poses,
        "frames": {k: {"label": v["label"]} for k, v in manifest["frames"].items()},
        "crops": {k: {"label": v["label"]} for k, v in manifest["crops"].items()},
        "tiers": {k: {"label": v["label"], "rows": v["rows"]} for k, v in manifest["tiers"].items()},
        "art": {},
    }

    runtime_tiers: dict[str, dict] = {}
    qa_tiles: list[Image.Image] = []

    for crop_id, ccfg in manifest["crops"].items():
        crop_aspect = (2.0 * ccfg["halfWidth"]) / (ccfg["bottom"] - ccfg["top"])
        crop_dir = FRAMES_DIR / crop_id
        crop_dir.mkdir(parents=True, exist_ok=True)
        compiled_preview["art"][crop_id] = {}

        cropped_by_frame: dict[str, Image.Image] = {}
        for frame_id, fcfg in manifest["frames"].items():
            cropped_by_frame[frame_id] = aligned_crop(sources[frame_id], tuple(fcfg["anchor"]), float(fcfg["unit"]), ccfg)

        # Harmonize exposure & color temperature across distinct source illustrations in OKLab
        if color_anchor and color_anchor in cropped_by_frame and color_strength > 0.0:
            anchor_mean, anchor_std = compute_oklab_stats(cropped_by_frame[color_anchor])
            # Reuse the base frame's exact stats for diff-derived frames so diff cells stay pixel-locked!
            base_stats: dict[str, tuple[np.ndarray, np.ndarray]] = {}
            for frame_id, fcfg in manifest["frames"].items():
                if not fcfg.get("diffBase"):
                    base_stats[frame_id] = compute_oklab_stats(cropped_by_frame[frame_id])
            for frame_id, fcfg in manifest["frames"].items():
                base_id = fcfg.get("diffBase") or frame_id
                if base_id == color_anchor:
                    continue
                src_m, src_s = base_stats[base_id]
                # Apply the exact same OKLab transform as its base frame
                arr = np.asarray(cropped_by_frame[frame_id].convert("RGBA"), dtype=np.float32)
                vis = arr[:, :, 3] >= 20
                lab = srgb_to_oklab(arr[:, :, :3] / 255.0)
                scale = np.array([
                    1.0 + color_strength * 0.65 * ((anchor_std[0] / src_s[0]) - 1.0),
                    1.0 + color_strength * 0.50 * ((anchor_std[1] / src_s[1]) - 1.0),
                    1.0 + color_strength * 0.50 * ((anchor_std[2] / src_s[2]) - 1.0),
                ], dtype=np.float32)
                shift = color_strength * (anchor_mean - src_m)
                adj = (lab - src_m[None, None, :]) * scale[None, None, :] + src_m[None, None, :] + shift[None, None, :]
                adj[:, :, 0] = np.clip(adj[:, :, 0], 0.0, 1.0)
                rgb = np.clip(oklab_to_srgb(adj) * 255.0, 0.0, 255.0)
                out = arr.copy()
                out[vis, :3] = rgb[vis]
                cropped_by_frame[frame_id] = Image.fromarray(out.astype(np.uint8), "RGBA")

        for frame_id, cropped in cropped_by_frame.items():
            cropped.save(crop_dir / f"{frame_id}.png")

        for tier_id, tcfg in manifest["tiers"].items():
            rows = int(tcfg["rows"])
            cols = max(16, int(round(rows * 2 * crop_aspect)))
            if cols % 2:
                cols += 1

            compiled_preview["art"][crop_id][tier_id] = {
                "cols": cols,
                "rows": rows,
                "quad": {},
                "half": {},
            }

            solved: dict[str, tuple] = {}
            all_rgb_samples: list[np.ndarray] = []

            for frame_id, cropped in cropped_by_frame.items():
                img_half = anime_downsample(cropped, cols, rows * 2, sat, alpha_thresh, despeckle)
                img_quad = anime_downsample(cropped, cols * 2, rows * 2, sat, alpha_thresh, despeckle)
                compiled_preview["art"][crop_id][tier_id]["half"][frame_id] = encode_halfblock_ansi(img_half)
                res = solve_quadrant_cells(img_quad)
                solved[frame_id] = res
                mask_out, fg_out, bg_out, fg_v, bg_v = res
                compiled_preview["art"][crop_id][tier_id]["quad"][frame_id] = quad_cells_to_ansi(
                    mask_out, fg_out, bg_out, fg_v, bg_v
                )
                if crop_id == runtime_crop:
                    if np.any(fg_v):
                        all_rgb_samples.append(fg_out[fg_v])
                    if np.any(bg_v):
                        all_rgb_samples.append(bg_out[bg_v])

            # Build compact quantized runtime tier for runtime_crop
            if crop_id == runtime_crop:
                pal_rgb = build_oklab_palette(np.vstack(all_rgb_samples), pal_k)
                pal_lab = srgb_to_oklab(pal_rgb.astype(np.float32) / 255.0)
                pal_hex = [f"#{r:02x}{g:02x}{b:02x}" for r, g, b in pal_rgb]

                q_frames: dict[str, tuple[np.ndarray, np.ndarray, np.ndarray]] = {}
                for frame_id, (m_out, fg_out, bg_out, fg_v, bg_v) in solved.items():
                    fg_i = quantize_to_palette(fg_out, fg_v, pal_lab)
                    bg_i = quantize_to_palette(bg_out, bg_v, pal_lab)
                    q_frames[frame_id] = (m_out, fg_i, bg_i)
                    if tier_id == "xl" and frame_id in ("peek", "front", "front_push", "front_glint2", "cheek", "shh", "side_3q", "side_3q_blink"):
                        # Render quantized QA tile so we inspect the EXACT runtime output
                        fg_q = np.where(fg_i[:, :, None] != 255, pal_rgb[np.minimum(fg_i, len(pal_rgb) - 1)], 0)
                        bg_q = np.where(bg_i[:, :, None] != 255, pal_rgb[np.minimum(bg_i, len(pal_rgb) - 1)], 0)
                        qa_tiles.append(render_quad_image(m_out, fg_q, bg_q, fg_i != 255, bg_i != 255, cell_w=5, cell_h=10))

                # Encode base frames as flat base64 byte triples (mask, fg, bg) and derived frames as sparse diffs!
                packed_frames: dict[str, dict] = {}
                for frame_id, fcfg in manifest["frames"].items():
                    m_out, fg_i, bg_i = q_frames[frame_id]
                    base_id = fcfg.get("diffBase")
                    if base_id and base_id in q_frames:
                        bm, bfg, bbg = q_frames[base_id]
                        diff = (m_out != bm) | (fg_i != bfg) | (bg_i != bbg)
                        ys, xs = np.where(diff)
                        patches = [
                            [int(y * cols + x), int(m_out[y, x]), int(fg_i[y, x]), int(bg_i[y, x])]
                            for y, x in zip(ys, xs)
                        ]
                        packed_frames[frame_id] = {"base": base_id, "p": patches}
                    else:
                        triples = np.stack([m_out, fg_i, bg_i], axis=-1).reshape(-1).astype(np.uint8)
                        packed_frames[frame_id] = {"raw": base64.b64encode(triples.tobytes()).decode("ascii")}

                runtime_tiers[tier_id] = {
                    "cols": cols,
                    "rows": rows,
                    "palette": pal_hex,
                    "frames": packed_frames,
                }

    # 1. Save full preview bundle for scripts/girl-preview.ts
    COMPILED_PREVIEW_PATH.write_bytes(
        gzip.compress(json.dumps(compiled_preview, ensure_ascii=False).encode("utf-8"), compresslevel=9)
    )

    # 2. Emit compact runtime TypeScript asset module: extension/src/omp-tabs-girl-art.ts
    ts_lines = [
        "// Generated by scripts/build-girl-art.py from assets/girl/manifest.json.",
        "// Do not hand-edit: tweak assets/girl/ sources or manifest and re-run the compiler.",
        "// Format: zlib-compressed JSON per tier ({ cols, rows, palette, frames }) using",
        "// 2x2 Unicode quadrant cells (mask 0..15, fg index, bg index; 255 = transparent)",
        "// with sparse cell diffs for animation frames.",
        'import { inflateSync } from "node:zlib";',
        "",
        "function inflateTier(blob: string) {",
        '  return JSON.parse(inflateSync(Buffer.from(blob, "base64")).toString("utf8"));',
        "}",
        "",
    ]
    for tier_id, tier_obj in runtime_tiers.items():
        const_name = f"TIER_{tier_id.upper()}"
        chunks = encode_ts_blob(tier_obj)
        ts_lines.append(f"const {const_name} = [")
        for ch in chunks:
            ts_lines.append(f'  "{ch}",')
        ts_lines.append('].join("");')
        ts_lines.append("")

    ts_lines.append("export const GIRL_ENTRANCE = " + json.dumps(manifest["entrance"]) + ";")
    ts_lines.append("export const GIRL_AMBIENT = " + json.dumps(manifest.get("ambient", {"frames": ["side_3q"], "stepMs": 220})) + ";")
    ts_lines.append("export const GIRL_IDLE = " + json.dumps(manifest["idle"]) + ";")
    ts_lines.append("export const GIRL_KEY_POSES = " + json.dumps(key_poses) + ";")
    ts_lines.append("export const GIRL_ART = {")
    for tier_id in runtime_tiers:
        ts_lines.append(f"  {tier_id}: inflateTier(TIER_{tier_id.upper()}),")
    ts_lines.append("};")
    ts_lines.append("")

    RUNTIME_TS_PATH.write_text("\n".join(ts_lines), encoding="utf-8")

    # 2b. Emit compact gzipped JSON for Go //go:embed in cmd/omp-tabs/girl_art.json.gz
    go_payload = {
        "entrance": manifest["entrance"],
        "ambient": manifest.get("ambient", {"frames": ["side_3q"], "stepMs": 320}),
        "idle": manifest["idle"],
        "keyPoses": key_poses,
        "tiers": runtime_tiers,
    }
    GO_EMBED_PATH.write_bytes(
        gzip.compress(json.dumps(go_payload, separators=(",", ":"), ensure_ascii=False).encode("utf-8"), compresslevel=9)
    )

    # 3. Save quantized runtime QA contact sheet (2 rows x 4 cols)
    if qa_tiles:
        pad = 12
        cols_n = 4
        rows_n = (len(qa_tiles) + cols_n - 1) // cols_n
        tw, th = qa_tiles[0].size
        sheet = Image.new("RGB", (cols_n * tw + (cols_n + 1) * pad, rows_n * th + (rows_n + 1) * pad), (12, 14, 18))
        for i, im in enumerate(qa_tiles):
            r_i, c_i = divmod(i, cols_n)
            sheet.paste(im, (pad + c_i * (tw + pad), pad + r_i * (th + pad)))
        sheet.save(PREVIEW_DIR / "contact-sheet.png")

    dt = time.perf_counter() - t0
    prev_kb = COMPILED_PREVIEW_PATH.stat().st_size / 1024
    rt_kb = RUNTIME_TS_PATH.stat().st_size / 1024
    go_kb = GO_EMBED_PATH.stat().st_size / 1024
    print(f"Built preview ({prev_kb:.1f} KB) + runtime TS ({rt_kb:.1f} KB) + Go embed ({go_kb:.1f} KB) in {dt:.2f}s")
    for tier_id, t_obj in runtime_tiers.items():
        diff_counts = {k: len(v["p"]) for k, v in t_obj["frames"].items() if "p" in v}
        print(f"  runtime {tier_id}: {t_obj['cols']}x{t_obj['rows']} ({len(t_obj['palette'])} colors) diffs={diff_counts}")


if __name__ == "__main__":
    main()

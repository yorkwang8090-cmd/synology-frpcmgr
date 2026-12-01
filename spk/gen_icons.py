#!/usr/bin/env python3
"""Generate 72x72 and 256x256 PNG icons for Synology SPK without external dependencies."""
import math
import os
import struct
import sys
import zlib


def make_png(width, height, rgba_bytes):
    def chunk(tag, data):
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", crc)

    raw = bytearray()
    stride = width * 4
    for y in range(height):
        raw.append(0)  # filter type 0
        raw.extend(rgba_bytes[y * stride : (y + 1) * stride])

    ihdr = struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", zlib.compress(bytes(raw), 9))
        + chunk(b"IEND", b"")
    )


def render_icon(size):
    buf = bytearray(size * size * 4)
    radius = size * 0.22
    pad = size * 0.04

    for y in range(size):
        ny = y / float(size)
        for x in range(size):
            nx = x / float(size)
            idx = (y * size + x) * 4

            # Rounded rectangle SDF
            cx = max(pad + radius, min(size - pad - radius, x + 0.5))
            cy = max(pad + radius, min(size - pad - radius, y + 0.5))
            dist = math.hypot(x + 0.5 - cx, y + 0.5 - cy) - radius
            alpha = max(0.0, min(1.0, 0.5 - dist))
            if alpha <= 0.0:
                continue

            # Blue gradient background
            t = (nx * 0.45 + ny * 0.55)
            r = int(0 + 14 * (1 - t))
            g = int(105 + 65 * (1 - t))
            b = int(205 + 45 * (1 - t))

            # Clean bold "F" glyph + tunnel dot accent
            in_f = (
                (0.28 <= nx <= 0.41 and 0.22 <= ny <= 0.78)
                or (0.28 <= nx <= 0.72 and 0.22 <= ny <= 0.34)
                or (0.28 <= nx <= 0.64 and 0.45 <= ny <= 0.56)
            )
            # Small circular node accent in bottom-right
            node_dist = math.hypot(nx - 0.68, ny - 0.70)
            in_node = node_dist <= 0.08

            if in_f:
                r, g, b = 255, 255, 255
            elif in_node:
                r, g, b = 125, 249, 255

            buf[idx] = r
            buf[idx + 1] = g
            buf[idx + 2] = b
            buf[idx + 3] = int(alpha * 255)

    return make_png(size, size, buf)


def main():
    out_dir = sys.argv[1] if len(sys.argv) > 1 else "."
    os.makedirs(out_dir, exist_ok=True)
    targets = [
        (64, "PACKAGE_ICON.PNG"),
        (256, "PACKAGE_ICON_256.PNG"),
        (16, "icon_16.png"),
        (24, "icon_24.png"),
        (32, "icon_32.png"),
        (48, "icon_48.png"),
        (64, "icon_64.png"),
        (72, "icon_72.png"),
        (256, "icon_256.png"),
    ]
    for size, name in targets:
        path = os.path.join(out_dir, name)
        with open(path, "wb") as f:
            f.write(render_icon(size))
        print(f"Generated {path}")


if __name__ == "__main__":
    main()

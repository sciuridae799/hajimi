"""Adapted from Hajimi's scripts/core/extract_media_frames.py (MIT).

Run only inside the existing offline document container. Input and output use pipes.
"""
import io
import sys

from PIL import Image, ImageDraw

with Image.open(io.BytesIO(sys.stdin.buffer.read()), formats=("GIF", "PNG", "WEBP")) as image:
    total = image.n_frames
    count = min(total, 6)
    if count <= 1:
        image.save(sys.stdout.buffer, format="PNG")
        sys.exit()
    cols = min(count, 3)
    rows = (count + cols - 1) // cols
    size, gap, title = 320, 8, 20
    grid = Image.new("RGB", (cols * (size + gap) + gap, rows * (size + gap + title) + gap), (245, 245, 247))
    draw = ImageDraw.Draw(grid)
    for i in range(count):
        idx = round(i * (total - 1) / (count - 1))
        image.seek(idx)
        frame = image.convert("RGBA")
        frame.thumbnail((size, size), Image.Resampling.LANCZOS)
        x = gap + (i % cols) * (size + gap)
        y = gap + (i // cols) * (size + gap + title)
        draw.text((x, y), f"#{idx+1}/{total}", fill="black")
        grid.paste(frame, (x + (size-frame.width)//2, y + title + (size-frame.height)//2), frame)
    grid.save(sys.stdout.buffer, format="PNG")

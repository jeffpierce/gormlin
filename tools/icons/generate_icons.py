"""Render the approved Gormlin head-silhouette sketch as OS app icons.

The geometry follows direction C in the 2026-08-28 Gormlin Mark Sketch.
Run from any directory with Pillow installed. Build scripts use the checked-in
outputs; they do not need Python on the target machine.
"""

from pathlib import Path
from PIL import Image, ImageDraw


HERE = Path(__file__).resolve().parent
SIZE = 1024
SCALE = 8
OFFSET = 32
BACKGROUND = "#241d38"
OUTLINE = "#5c4b85"
MARK = "#f1eefb"


def pt(x, y):
    return (OFFSET + x * SCALE, OFFSET + y * SCALE)


def quad(start, control, end, steps=48):
    return [
        pt(
            (1 - t) ** 2 * start[0] + 2 * (1 - t) * t * control[0] + t**2 * end[0],
            (1 - t) ** 2 * start[1] + 2 * (1 - t) * t * control[1] + t**2 * end[1],
        )
        for t in (n / steps for n in range(steps + 1))
    ]


image = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
draw = ImageDraw.Draw(image)
draw.rounded_rectangle((8, 8, SIZE - 9, SIZE - 9), radius=225, fill=BACKGROUND, outline=OUTLINE, width=12)
draw.polygon([pt(*p) for p in ((30, 46), (36, 16), (56, 34))], fill=MARK)
draw.polygon([pt(*p) for p in ((90, 46), (84, 16), (64, 34))], fill=MARK)
draw.ellipse((*pt(22, 30), *pt(98, 99)), fill=MARK)

# Cut the band out of the head, then restore its two solid eyes.
band = quad((24, 58), (60, 76), (96, 58))
band += quad((96, 58), (95, 70), (80, 76))[1:]
band += quad((80, 76), (60, 81), (40, 76))[1:]
band += quad((40, 76), (25, 70), (24, 58))[1:]
draw.polygon(band, fill=BACKGROUND)
for x in (44, 76):
    draw.ellipse((*pt(x - 4.5, 71 - 4.5), *pt(x + 4.5, 71 + 4.5)), fill=MARK)

image.save(HERE / "gormlin-1024.png", optimize=True)
image.save(
    HERE / "gormlin.ico",
    format="ICO",
    sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)],
)

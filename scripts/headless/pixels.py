"""usage: pixels.py SCREENSHOT < "PATH X Y WIDTH HEIGHT" lines, then the page area as AREA X Y WIDTH HEIGHT

Compares the part of every tile that lies in the area with the screenshot at the same place. Prints how many tiles and
pixels were compared and how many pixels differ."""
import sys

from PIL import Image, ImageChops

screen = Image.open(sys.argv[1]).convert("RGB")
rows = [line.split() for line in sys.stdin if line.strip()]
ax, ay, aw, ah = (int(v) for v in next(r for r in rows if r[0] == "AREA")[1:])
tiles = compared = different = 0
for path, *numbers in (r for r in rows if r[0] != "AREA"):
    x, y, w, h = (float(v) for v in numbers)
    if abs(x - round(x)) > 0.01 or abs(y - round(y)) > 0.01:
        sys.exit(f"tile at {x}, {y} is not on a whole device pixel")
    x, y, w, h = round(x), round(y), int(w), int(h)
    left, top, right, bottom = max(x, ax), max(y, ay), min(x + w, ax + aw), min(y + h, ay + ah)
    if right <= left or bottom <= top:
        continue
    tile = Image.open(path).convert("RGB").crop((left - x, top - y, right - x, bottom - y))
    shown = screen.crop((left, top, right, bottom))
    mask = ImageChops.difference(tile, shown).convert("L").point(lambda v: 255 if v else 0)
    tiles += 1
    compared += tile.width * tile.height
    different += mask.histogram()[255]
print(tiles, compared, different)

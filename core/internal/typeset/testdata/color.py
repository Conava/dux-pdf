# Builds color.ttf, a font whose emoji are stored as layers of paint (COLR and CPAL): python3 color.py
# (needs fontTools).
import pathlib

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib.tables import otTables as ot

F = ot.PaintFormat
RED, BLUE, YELLOW, CYAN, WHITE, BLACK, GREEN = range(7)
PALETTE = [(1, 0, 0, 1), (0, 0, 1, 1), (1, 1, 0, 1), (0, 1, 1, 1), (1, 1, 1, 1), (0, 0, 0, 1), (0, 1, 0, 1)]


def square(x0, y0, x1, y1):
    pen = TTGlyphPen(None)
    pen.moveTo((x0, y0))
    for point in ((x0, y1), (x1, y1), (x1, y0)):
        pen.lineTo(point)
    pen.closePath()
    return pen.glyph()


def solid(color):
    return {"Format": F.PaintSolid, "PaletteIndex": color, "Alpha": 1}


def fill(glyph, paint):
    return {"Format": F.PaintGlyph, "Glyph": glyph, "Paint": paint}


def layers(*paints):
    return {"Format": F.PaintColrLayers, "Layers": list(paints)}


def again(glyph, times):
    return layers(*[{"Format": F.PaintColrGlyph, "Glyph": glyph}] * times)


def line(*colors):
    return {"Extend": "pad", "ColorStop": [(i / (len(colors) - 1), c) for i, c in enumerate(colors)]}


def blend(mode, source, backdrop):
    return {"Format": F.PaintComposite, "CompositeMode": mode, "SourcePaint": source, "BackdropPaint": backdrop}


paints = {
    "layered": layers(fill("full", solid(RED)), fill("quarter", solid(BLUE))),
    "linear": fill("full", {"Format": F.PaintLinearGradient, "ColorLine": line(RED, BLUE),
                            "x0": 0, "y0": 0, "x1": 1000, "y1": 0, "x2": 0, "y2": 1000}),
    "radial": fill("full", {"Format": F.PaintRadialGradient, "ColorLine": line(WHITE, BLACK),
                            "x0": 500, "y0": 400, "r0": 0, "x1": 500, "y1": 400, "r1": 500}),
    "sweep": fill("full", {"Format": F.PaintSweepGradient, "ColorLine": line(RED, BLUE),
                           "centerX": 500, "centerY": 400, "startAngle": 0, "endAngle": 360}),
    "moved": {"Format": F.PaintTranslate, "dx": 500, "dy": 500, "Paint": fill("quarter", solid(BLUE))},
    "multiplied": blend("multiply", fill("full", solid(CYAN)), fill("full", solid(YELLOW))),
    "cut": blend("dest_out", fill("quarter", solid(BLUE)), fill("full", solid(RED))),
    "old": [("full", GREEN), ("quarter", YELLOW)],
    "faded": fill("full", {"Format": F.PaintLinearGradient,
                           "ColorLine": {"Extend": "pad", "ColorStop": [{"StopOffset": 0, "PaletteIndex": RED, "Alpha": 1},
                                                                        {"StopOffset": 1, "PaletteIndex": BLACK, "Alpha": 0}]},
                           "x0": 0, "y0": 0, "x1": 1000, "y1": 0, "x2": 0, "y2": 1000}),
    "itself": {"Format": F.PaintColrGlyph, "Glyph": "itself"},
    "many": again("many2", 30),
    "many2": again("many3", 30),
    "many3": again("many4", 30),
    "many4": layers(fill("full", solid(RED)), fill("full", solid(BLUE))),
}
CHARS = dict(zip(range(0x1F600, 0x1F60B), ["layered", "linear", "radial", "sweep", "moved", "multiplied", "cut",
                                           "old", "itself", "many", "faded"]))
CHARS[0x20] = "space"

names = [".notdef", "space", "full", "quarter", *paints]
outlines = {n: TTGlyphPen(None).glyph() for n in names}
outlines["full"] = outlines["itself"] = square(0, -100, 1000, 900)
outlines["quarter"] = square(0, -100, 500, 400)

builder = FontBuilder(1000, isTTF=True)
builder.setupGlyphOrder(names)
builder.setupCharacterMap(CHARS)
builder.setupGlyf(outlines)
builder.setupHorizontalMetrics({n: (1000, 0) for n in names})
builder.setupHorizontalHeader(ascent=900, descent=-100)
builder.setupNameTable({"familyName": "Test Color", "styleName": "Regular"})
builder.setupOS2(sTypoAscender=900, sTypoDescender=-100)
builder.setupPost()
builder.setupCPAL([PALETTE])
builder.setupCOLR(paints, clipBoxes={n: (0, -100, 1000, 900) for n in paints})
font = builder.font
font["head"].created = font["head"].modified = 0
font.recalcTimestamp = False
font.save(pathlib.Path(__file__).with_name("color.ttf"))

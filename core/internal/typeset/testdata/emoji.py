# Builds emoji.ttf, a font of plain colored rectangles stored the way Noto Color Emoji stores its
# pictures: python3 emoji.py (needs fontTools and Pillow).
import io
import pathlib

from fontTools.feaLib.builder import addOpenTypeFeaturesFromString
from fontTools.fontBuilder import FontBuilder
from fontTools.ttLib import newTable
from fontTools.ttLib.tables import C_B_D_T_, E_B_D_T_, E_B_L_C_
from PIL import Image

CHARS = {
    0x20: "space", 0x200D: "zwj", 0x31: "one", 0x20E3: "keycap", 0xA9: "copyright", 0x2764: "heart",
    0x1F600: "grin", 0x1F44D: "thumb", 0x1F3FD: "tone", 0x1F469: "woman", 0x1F467: "girl",
    0x1F1E9: "d", 0x1F1EA: "e", 0x1F5A5: "desktop", 0x1F4A9: "broken", 0x1F4BE: "huge",
}
JOINED = ["one_keycap", "thumb_tone", "woman_girl", "d_e"]
FEATURES = """
languagesystem DFLT dflt;
feature ccmp {
  sub one keycap by one_keycap;
  sub thumb tone by thumb_tone;
  sub woman zwj girl by woman_girl;
  sub d e by d_e;
} ccmp;
"""

names = [".notdef", *CHARS.values(), *JOINED]
pictures = [n for n in names if n not in (".notdef", "space", "zwj")]


def png(name, width, height):
    if name == "huge":
        width = height = 600
    seed = names.index(name)
    out = io.BytesIO()
    Image.new("RGBA", (width, height), (200, seed * 10, 255 - seed * 10, 255)).save(out, "PNG")
    return out.getvalue()[:60] if name == "broken" else out.getvalue()


def strike(ppem, width, height, rise):
    s = E_B_L_C_.Strike()
    size = s.bitmapSizeTable
    size.colorRef, size.ppemX, size.ppemY, size.bitDepth, size.flags = 0, ppem, ppem, 32, 1
    for side in ("hori", "vert"):
        line = E_B_L_C_.SbitLineMetrics()
        for field in ("caretSlopeNumerator", "caretSlopeDenominator", "caretOffset", "minOriginSB", "minAdvanceSB",
                      "maxBeforeBL", "minAfterBL", "pad1", "pad2"):
            setattr(line, field, 0)
        line.ascender, line.descender, line.widthMax = rise, rise - height, width
        setattr(size, side, line)
    index = E_B_L_C_.eblc_index_sub_table_1(b"", None)
    index.indexFormat, index.imageFormat, index.names = 1, 17, pictures
    s.indexSubTables = [index]
    data = {}
    for name in pictures:
        glyph = C_B_D_T_.cbdt_bitmap_format_17(b"", None)
        glyph.metrics = E_B_D_T_.SmallGlyphMetrics()
        glyph.metrics.height, glyph.metrics.width = height, width
        glyph.metrics.BearingX, glyph.metrics.BearingY, glyph.metrics.Advance = 0, rise, width
        glyph.imageData = png(name, width, height)
        data[name] = glyph
    return s, data


builder = FontBuilder(2048, isTTF=True)
builder.setupGlyphOrder(names)
builder.setupCharacterMap(CHARS)
builder.setupGlyf({})
builder.setupHorizontalMetrics({n: (0 if n == "zwj" else 2550, 0) for n in names})
builder.setupHorizontalHeader(ascent=1900, descent=-500)
builder.setupNameTable({"familyName": "Test Emoji", "styleName": "Regular"})
builder.setupOS2(sTypoAscender=1900, sTypoDescender=-500)
builder.setupPost()
font = builder.font
addOpenTypeFeaturesFromString(font, FEATURES)
del font["glyf"], font["loca"]
strikes = [strike(32, 40, 38, 30), strike(109, 136, 128, 101)]
font["CBLC"], font["CBDT"] = newTable("CBLC"), newTable("CBDT")
font["CBLC"].version = font["CBDT"].version = 3.0
font["CBLC"].strikes = [s for s, _ in strikes]
font["CBDT"].strikeData = [d for _, d in strikes]
font["head"].created = font["head"].modified = 0
font.recalcTimestamp = False
font.save(pathlib.Path(__file__).with_name("emoji.ttf"))

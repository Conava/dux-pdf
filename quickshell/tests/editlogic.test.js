"use strict";

const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const read = file => fs.readFileSync(path.join(__dirname, file), "utf8").replace(/^\.(pragma library|import .*)$/gm, "");
const Content = vm.runInNewContext(read("../Common/PageContent.js") + "\n;({ bounds, inBox, inQuads, onStrokes })");
const E = vm.runInNewContext(read("../Modules/Edit/EditLogic.js") + "\n;({ hit, clampedMove, resized, boxFor, noteAt, strokePath, translated, endingPath, cloudPath, belongs, strokePause, onText, lookOf, changed, frameRadius, turnedBox, uprightBox, fitted, calloutPath, textSizes, steppedSize, textSize })", { Content });
const plain = value => JSON.parse(JSON.stringify(value));

const note = { id: "note", kind: "note", rect: [100, 100, 20, 20] };
const highlight = { id: "highlight", kind: "highlight", rect: [50, 95, 200, 30], quads: [[50, 95, 250, 95, 50, 125, 250, 125]] };
const drawing = { id: "drawing", kind: "ink", rect: [0, 0, 300, 300], width: 2, strokes: [[10, 10, 290, 290]] };

test("a click finds the topmost annotation by its shape", () => {
    const on = (annots, x, y) => E.hit(annots, x, y, 4)?.id ?? null;
    assert.equal(on([note, highlight], 110, 110), "note", "a note lies above a markup");
    assert.equal(on([highlight, drawing], 110, 110), "drawing", "the last one is on top");
    assert.equal(on([drawing], 200, 100), null, "inside the drawing's box but not on its line");
    assert.equal(on([drawing], 104, 100), "drawing", "a little beside the line");
    assert.equal(on([note], 97, 97), "note", "a little beside the note");
    assert.equal(on([note], 90, 90), null);
});

test("an annotation stays on the page while it moves", () => {
    for (const [dx, dy, want] of [
        [10, -20, [10, -20]],
        [-500, 5000, [-100, 680]],
        [5000, -5000, [480, -100]],
    ])
        assert.deepEqual(plain(E.clampedMove([100, 100, 20, 20], dx, dy, 600, 800)), want);
    assert.deepEqual(plain(E.clampedMove([-30, 0, 20, 20], 5, 0, 600, 800)), [30, 0], "one from outside comes in");
    assert.deepEqual(plain(E.clampedMove([-10, 0, 700, 20], 5, 0, 600, 800)), [5, 0], "one wider than the page moves freely");
});

test("a text box keeps the opposite edge and never gets smaller than its text", () => {
    const box = [100, 100, 200, 50];
    for (const [handle, dx, dy, want] of [
        ["se", 30, 40, [100, 100, 230, 90]],
        ["se", -500, -500, [100, 100, 24, 30]],
        ["nw", -10, -20, [90, 80, 210, 70]],
        ["nw", 500, 500, [276, 120, 24, 30]],
        ["n", 99, 10, [100, 110, 200, 40]],
        ["e", 999, 99, [100, 100, 500, 50]],
        ["w", -999, 0, [0, 100, 300, 50]],
    ])
        assert.deepEqual(plain(E.resized(box, handle, dx, dy, 24, 30, 600, 800)), want, handle);
    for (const [from, handle, dx, dy, want] of [
        [box, "e", -100, 0, [100, 100, 100, 90]],
        [box, "w", 100, 0, [200, 100, 100, 90]],
        [box, "ne", -100, 0, [100, 60, 100, 90]],
        [[100, 740, 200, 50], "e", -100, 0, [100, 710, 100, 90]],
        [[100, 10, 200, 50], "ne", -100, 0, [100, 0, 100, 90]],
    ])
        assert.deepEqual(plain(E.resized(from, handle, dx, dy, 24, 90, 600, 800)), want, `${handle} from ${from}`);
});

test("a new text box fits on the page", () => {
    assert.deepEqual(plain(E.boxFor([100, 100], [100, 100], 160, 24, 16, 600, 800)), [100, 92, 160, 16], "a click puts its first line at the pointer");
    assert.deepEqual(plain(E.boxFor([590, 799], [590, 799], 160, 24, 16, 600, 800)), [440, 784, 160, 16]);
    assert.deepEqual(plain(E.boxFor([300, 200], [100, 250], 160, 24, 16, 600, 800)), [100, 200, 200, 50], "drawn from right to left");
    assert.deepEqual(plain(E.boxFor([10, 10], [10, 10], 160, 24, 16, 100, 100)), [0, 2, 100, 16], "a page narrower than the usual box");
    assert.deepEqual(plain(E.noteAt(595, 3, 20, 600, 800)), [580, 0, 20, 20]);
});

test("a drawn line passes through its points and keeps corners sharp", () => {
    assert.equal(E.strokePath([5, 5], 0, 0), "M5 5L5 5", "a dot");
    assert.equal(E.strokePath([0, 0, 30, 0, 60, 0], 0, 2), "M0 0C10 0 20 0 30 0C40 0 50 0 60 0");
    assert.equal(E.strokePath([0, 0, 30, 0, 30, 30], 0, 2), "M0 0C10 0 30 0 30 0C30 0 30 20 30 30", "the corner's control points lie on it");
});

test("a line in pieces has the same curve as in one", () => {
    const points = [0, 0, 10, 4, 20, 5, 31, 3, 40, 9, 55, 20];
    const whole = E.strokePath(points, 0, 5).split("C");
    const pieces = [...E.strokePath(points, 0, 3).split("C").slice(1), ...E.strokePath(points, 3, 5).split("C").slice(1)];
    assert.deepEqual(plain(pieces), plain(whole.slice(1)));
    assert.ok(E.strokePath(points, 3, 5).startsWith("M31 3"));
});

test("a moved copy leaves the original alone", () => {
    const moved = E.translated(drawing, 5, -5);
    assert.deepEqual(plain(moved.strokes), [[15, 5, 295, 285]]);
    assert.deepEqual(plain(moved.rect), [5, -5, 300, 300]);
    assert.deepEqual(drawing.strokes, [[10, 10, 290, 290]]);
});

// [pause before it in ms, x, y, x, y, ...] each
function drawings(...strokes) {
    const all = [];
    for (const [pause, ...points] of strokes) {
        const last = all.at(-1);
        if (last && pause < E.strokePause && E.belongs(last, points))
            last.push(points);
        else
            all.push([points]);
    }
    return all.map(drawing => drawing.length);
}
const circle = (x, y, r) => Array.from({ length: 17 }, (_, i) => [x + r * Math.sin(i * Math.PI / 8), y - r * Math.cos(i * Math.PI / 8)]).flat();
// letters of a height next to each other, each a stroke down and up
const word = (x, y, height, letters, pause = 200) => Array.from({ length: letters }, (_, i) => [pause, x + i * height * 0.8, y - height, x + i * height * 0.8 + height * 0.3, y, x + i * height * 0.8 + height * 0.5, y - height]);
const after = (pause, [[, ...first], ...rest]) => [[pause, ...first], ...rest];

test("strokes that belong together are one drawing", () => {
    for (const size of [25, 40, 55, 80]) {
        const at = (x, y) => [200 + x * size, 200 + y * size];
        const face = [1500, ...circle(200, 200, size)];
        const mouth = [1500, ...at(-0.5, 0.3), ...at(0, 0.6), ...at(0.5, 0.3)];
        for (const [name, height] of [["dots", 0.03], ["short lines", 0.25]]) {
            const eyes = [-0.35, 0.35].map(x => [1200, ...at(x, -0.3), ...at(x, -0.3 + height)]);
            assert.deepEqual(drawings(face, ...eyes, mouth), [4], `face first, ${size}, ${name}`);
            assert.deepEqual(drawings(...eyes, mouth, face), [4], `face last, ${size}, ${name}`);
            assert.deepEqual(drawings(mouth, ...eyes, face), [4], `mouth first, ${size}, ${name}`);
        }
    }
    assert.deepEqual(drawings(...word(100, 300, 20, 7), [900, 120, 272, 120, 273], [600, 168, 272, 168, 273]), [9], "a word with its dots last");
    assert.deepEqual(drawings(...word(100, 300, 8, 5), [1500, 100, 296, 130, 296]), [6], "a small word crossed out");
    assert.deepEqual(drawings([0, 100, 100, 300, 250], [1000, 300, 250, 280, 240], [500, 300, 250, 296, 230]), [3], "an arrow");
    assert.deepEqual(drawings([0, ...circle(200, 200, 20)], [1000, 20, 210, 400, 190]), [2], "a line from far away through it");
});

test("strokes far apart or late are drawings of their own", () => {
    assert.deepEqual(drawings(...word(100, 300, 20, 5), ...after(700, word(215, 300, 20, 4))), [5, 4], "two words in a line");
    for (const size of [8, 10, 14]) {
        const ticks = [0, 25, 50].map(y => [400, 100, 100 + y + size / 2, 100 + size / 3, 100 + y + size, 100 + size, 100 + y]);
        assert.deepEqual(drawings(...ticks), [1, 1, 1], `ticks of ${size} in rows`);
    }
    assert.deepEqual(drawings([0, 100, 100, 105, 108, 115, 90], [300, 400, 100, 405, 108, 415, 90]), [1, 1], "ticks far apart, however fast");
    assert.deepEqual(drawings([0, ...circle(100, 100, 15)], [1500, 95, 95, 105, 105], [1500, ...circle(180, 100, 15)], [1200, 175, 95, 185, 105]), [2, 2], "two small drawings, one after the other");
    assert.deepEqual(drawings([0, ...circle(200, 200, 40)], [3500, 186, 188, 186, 190]), [1, 1], "a pause ends it");
});

const box = { id: "box", kind: "textbox", rect: [100, 100, 200, 16], color: "#000000", fill: "", border: 0, padding: 4 };

test("a very low text box still has an inside", () => {
    assert.ok(E.onText({ kind: "textbox", rect: [100, 100, 200, 4], border: 0 }, 110, 102, 3));
});

test("only the options that differ are sent for a text box", () => {
    const look = E.lookOf({ kind: "textbox", color: "#e5484d", border: 2 });
    assert.deepEqual(plain(look), { color: "#e5484d", fill: "", border: 2, borderColor: "#e5484d", radius: 0, fontSize: 12 }, "what a box doesn't say");
    assert.equal(E.lookOf({ kind: "textbox", color: "#000000", fontSize: 30 }).fontSize, 30);
    assert.deepEqual(plain(E.changed(look, look)), {});
    assert.deepEqual(plain(E.changed(Object.assign({}, look, { fill: "#ffffff", radius: 4 }), look)), { fill: "#ffffff", radius: 4 });
});

test("the text size steps through the usual ones, from 6 to 96 points", () => {
    for (const [size, by, want] of [
        [12, 1, 14], [12, -1, 11], [13, 1, 14], [13, -1, 12], [6, -1, 6], [96, 1, 96],
        // a box of another app can be outside of the range, and a step never goes the other way
        [200, -1, 96], [200, 1, 200], [4, 1, 6], [4, -1, 4]
    ])
        assert.equal(E.steppedSize(size, by), want, `${size} by ${by}`);
    assert.equal(E.textSizes[0], 6);
    assert.equal(E.textSizes.at(-1), 96);
});

test("a typed text size is taken only in the range", () => {
    for (const [typed, want] of [["6", 6], ["96", 96], [" 13 ", 13], ["10.5", 10.5], ["10,5", 10.5], ["5", 0], ["97", 0], ["", 0], ["big", 0]])
        assert.equal(E.textSize(typed), want, typed);
});

test("the corners of a frame are round around the middle of its line", () => {
    assert.equal(E.frameRadius(4, 1, 208, 24), 4.5);
    assert.equal(E.frameRadius(4, 0, 208, 24), 4);
    assert.equal(E.frameRadius(0, 2, 208, 24), 0, "square stays square");
    assert.equal(E.frameRadius(40, 2, 208, 24), 13, "never more than half of the shorter side");
});

test("a text that lies sideways is resized along its lines", () => {
    // read from top to bottom, so its lines are 160 long and its height is the 40 across
    const box = [300, 100, 40, 160];
    const turned = (handle, dx, dy, least, fits = false) => plain(E.resized(box, handle, dx, dy, 24, least, 600, 800, 1, fits));
    assert.deepEqual(turned("e", 30, 0, 16), [300, 100, 70, 160], "the lines stay as long as they are");
    assert.deepEqual(turned("e", -200, 0, 16), [300, 100, 16, 160]);
    assert.deepEqual(turned("s", 0, -80, 80), [260, 100, 80, 80], "shorter lines need more room, away from the first line");
    assert.deepEqual(turned("s", 0, 40, 16, true), [324, 100, 16, 200], "one that fits its text stays so");
    assert.deepEqual(turned("se", -500, -500, 16), [300, 100, 16, 24]);
    for (const [turns, want] of [[0, [100, 100, 200, 90]], [1, [10, 100, 290, 50]], [2, [100, 60, 200, 90]], [3, [100, 100, 290, 50]]]) {
        const [handle, least] = turns % 2 ? ["n", 290] : ["e", 90];
        assert.deepEqual(plain(E.resized([100, 100, 200, 50], handle, 0, 0, 24, least, 600, 800, turns)), want, `${turns} turns`);
    }
});

test("a box around a text keeps the side of its first line", () => {
    const box = [100, 100, 40, 160];
    assert.deepEqual(plain(E.uprightBox(box, 1, 600, 800).slice(2)), [160, 40]);
    for (const turns of [0, 1, 2, 3])
        assert.deepEqual(plain(E.turnedBox(E.uprightBox(box, turns, 600, 800), turns, ...(turns % 2 ? [800, 600] : [600, 800]))), box);
    assert.deepEqual(plain(E.fitted(box, 60, 0, 600, 800)), [100, 100, 40, 60]);
    assert.deepEqual(plain(E.fitted(box, 60, 1, 600, 800)), [80, 100, 60, 160]);
    assert.deepEqual(plain(E.fitted(box, 60, 2, 600, 800)), [100, 200, 40, 60]);
    assert.deepEqual(plain(E.fitted(box, 60, 3, 600, 800)), [100, 100, 60, 160]);
    assert.deepEqual(plain(E.fitted([100, 780, 40, 20], 60, 0, 600, 800)), [100, 740, 40, 60], "on the page");
    // as the backend does it: a side that was off the page before stays there
    assert.deepEqual(plain(E.fitted([100, 780, 40, 40], 60, 0, 600, 800)), [100, 760, 40, 60]);
    assert.deepEqual(plain(E.fitted([100, -10, 40, 40], 60, 0, 600, 800)), [100, -10, 40, 60]);
    assert.deepEqual(plain(E.fitted([-20, 100, 40, 160], 60, 1, 600, 800)), [-20, 100, 60, 160]);
    assert.deepEqual(plain(E.fitted([10, 100, 40, 160], 60, 1, 600, 800)), [0, 100, 60, 160]);
});

test("a callout leads from its tip to the side of the box that faces it", () => {
    const annot = { kind: "textbox", padding: 5, callout: [10, 100] };
    const path = (box, asDrawn = false) => E.calloutPath(annot, box, asDrawn);
    assert.equal(path([105, 85, 90, 30]), "M10 100L100 100");
    assert.equal(path([5, 5, 90, 30]), "M10 100L50 40", "moved above the tip");
    assert.equal(path([5, 80, 90, 30]), "", "none while the box is over the tip");
    assert.equal(E.calloutPath({ kind: "textbox" }, [0, 0, 9, 9], true), "");
});

test("a callout bends at its knee and leads to the side that faces the knee", () => {
    const annot = { kind: "textbox", padding: 5, callout: [10, 100, 40, 60] };
    const path = (box, asDrawn = false) => E.calloutPath(annot, box, asDrawn);
    assert.equal(path([105, 45, 90, 30]), "M10 100L40 60L100 60");
    assert.equal(path([45, 85, 90, 30]), "M10 100L40 60L90 80", "the side that faces the knee, not the tip");
    assert.equal(path([20, 50, 90, 30]), "M10 100L65 85", "straight while the knee is under the box");
    annot.drawn = [10, 100, 40, 60, 101, 60];
    assert.equal(path([105, 45, 90, 30], true), "M10 100 40 60 101 60M10 100L40 60L100 60", "with the line another app drew");
});

test("a knee on the tip or on the box is no bend", () => {
    const box = [105, 85, 90, 30];
    for (const knee of [[10, 100], [10.2, 100], [100, 100], [99.8, 100]]) {
        const annot = { kind: "textbox", padding: 5, ending: "OpenArrow", callout: [10, 100, ...knee] };
        assert.equal(E.calloutPath(annot, box, false), "M10 100L100 100", `knee at ${knee}`);
        assert.equal(E.endingPath(annot, box), "M16 97L10 100L16 103", `knee at ${knee}`);
    }
});

test("the ending of a callout sits at its tip and follows the width of the line", () => {
    const annot = { kind: "textbox", padding: 5, border: 2, callout: [10, 100] };
    const box = [105, 85, 90, 30];
    const ending = (name, more) => E.endingPath(Object.assign({ ending: name }, annot, more), box);
    const line = name => E.calloutPath(Object.assign({ ending: name }, annot), box, false);
    assert.equal(ending("OpenArrow"), "M22 94L10 100L22 106");
    assert.equal(ending("ClosedArrow"), "M22 94L10 100L22 106Z");
    assert.equal(line("ClosedArrow"), "M22 100L100 100", "the line ends at the arrow");
    assert.equal(ending("ROpenArrow"), "M10 94L22 100L10 106");
    assert.equal(ending("RClosedArrow"), "M10 94L22 100L10 106Z");
    assert.equal(ending("Butt"), "M10 106L10 94");
    assert.equal(ending("Slash"), "M7 105.196L13 94.804");
    assert.equal(ending("Square"), "M4 106L16 106L16 94L4 94Z");
    assert.equal(line("Square"), "M16 100L100 100");
    assert.equal(ending("Diamond"), "M16 100L10 94L4 100L10 106Z");
    assert.equal(ending("Circle"), "M16 100C16 96.686 13.314 94 10 94C6.686 94 4 96.686 4 100C4 103.314 6.686 106 10 106C13.314 106 16 103.314 16 100Z");
    assert.equal(ending("OpenArrow", { border: 0 }), "M16 97L10 100L16 103", "a line of 1 pt without a border");
    assert.equal(ending("Wiggle") + ending("") + ending("None"), "");
});

test("a cloudy border bulges out of the box", () => {
    // arcs of 4 + 5 * 1 + 2 = 11 points, two along 22 and one along 11
    assert.equal(E.cloudPath([0, 0, 22, 11], 1, 2), "M0 11C0 16.867 11 16.867 11 11C11 16.867 22 16.867 22 11C27.867 11 27.867 0 22 0"
        + "C22 -5.867 11 -5.867 11 0C11 -5.867 0 -5.867 0 0C-5.867 0 -5.867 11 0 11Z");
    assert.equal(E.cloudPath([0, 0, 1e6, 1e6], 2, 1).split("C").length - 1, 800, "as many arcs as the backend draws at most");
});

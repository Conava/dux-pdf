.pragma library
.import "../DCommon/Common/StockTheme.js" as StockTheme

const MAX_AUTHOR = 200;

// The backend checks the same values, in core/internal/settings. read() gives undefined for a value that can't be used.
const SPEC = {
    author: {
        def: "",
        read: value => typeof value === "string" ? cleanName(value) : undefined
    },
    openIn: oneOf("tab", "window"),
    fit: oneOf("page", "width"),
    theme: oneOf("auto", "light", "dark"),
    colorSource: oneOf("auto", "preset"),
    preset: oneOf(...StockTheme.presetNames()),
    font: oneOf("auto", "system", "builtin"),
    fontWeight: whole(400, 100, 900),
    fontScale: number(1, 0.75, 1.5),
    corners: oneOf("auto", "custom"),
    radius: whole(50, 0, 100),
    motion: oneOf("auto", "custom"),
    reduceMotion: flag(false),
    duration: whole(2, -1, 4),
    spring: whole(1, 0, 2),
    ripple: flag(true)
};

function oneOf(...values) {
    return {
        def: values[0],
        read: value => values.includes(value) ? value : undefined
    };
}

function number(def, min, max) {
    return {
        def: def,
        read: value => Number.isFinite(value) && value >= min && value <= max ? value : undefined
    };
}

function whole(def, min, max) {
    return {
        def: def,
        read: value => Number.isInteger(value) && value >= min && value <= max ? value : undefined
    };
}

function flag(def) {
    return {
        def: def,
        read: value => typeof value === "boolean" ? value : undefined
    };
}

function cleanName(name) {
    const trimmed = name.replace(/[\x00-\x1f\x7f-\x9f]/g, "").trim();
    return trimmed.length > MAX_AUTHOR ? Array.from(trimmed).slice(0, MAX_AUTHOR).join("").trim() : trimmed;
}

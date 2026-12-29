.pragma library

const holding = ["text", "checkbox", "radio", "dropdown", "list"];

function takesInput(field) {
    return !field.readOnly && holding.includes(field.type);
}

// how many characters a text field takes, 0 for any number
function limit(field) {
    return field.maxLength || (field.multiline ? 0 : field.comb);
}

// Such fields stand in rows, one for each character, and the keyboard goes through them by itself.
function holdsOne(field) {
    return field.type === "text" && !field.multiline && limit(field) === 1;
}

// whether a click does something: a push button says itself what it does
function acts(field, canFill) {
    return field.type === "button" ? !!field.press : canFill && takesInput(field);
}

// A group of radio buttons is one stop: its chosen button, or the first.
function stops(fields) {
    const groups = {};
    for (const field of fields.filter(field => field.type === "radio" && takesInput(field))) {
        if (!groups[field.name] || field.values[0] === field.on)
            groups[field.name] = field;
    }
    return fields.filter(field => takesInput(field) && (field.type !== "radio" || groups[field.name] === field));
}

// The stop before or after the field with this id, or null at the end of the page.
function step(fields, id, by) {
    const at = fields.findIndex(field => field.id === id);
    if (at < 0)
        return null;
    const current = fields[at];
    const found = stops(fields);
    let place = found.findIndex(field => field.id === id);
    if (place < 0 && current.type === "radio")
        place = found.findIndex(field => field.type === "radio" && field.name === current.name);
    if (place >= 0)
        return found[place + by] ?? null;
    const rest = found.filter(field => (fields.indexOf(field) - at) * by > 0);
    return (by > 0 ? rest[0] : rest[rest.length - 1]) ?? null;
}

function edge(fields, by) {
    const found = stops(fields);
    return (by > 0 ? found[0] : found[found.length - 1]) ?? null;
}

function sibling(fields, id, by) {
    const current = fields.find(field => field.id === id);
    if (current?.type !== "radio")
        return null;
    const group = fields.filter(field => field.type === "radio" && field.name === current.name && takesInput(field));
    return group[(group.indexOf(current) + by + group.length) % group.length] ?? null;
}

// The field with text at the first of the places that has one. They are all of the same page.
function textAt(fields, places) {
    // the two rects are read by different libraries
    const same = (a, b) => a.every((value, i) => Math.abs(value - b[i]) < 0.5);
    const texts = fields.filter(field => takesInput(field) && (field.type === "text" || field.editable));
    for (const place of places) {
        const found = texts.find(field => same(place.rect, field.rect));
        if (found)
            return found;
    }
    return null;
}

// what a click on a checkbox or radio button makes of the values
function toggled(field, values) {
    if (values[0] !== field.on)
        return [field.on];
    return field.keepsOne ? values : [];
}

// [text, cursor] with at most max code points, taken from before the cursor, where the typing was
function limited(text, cursor, max) {
    const before = Array.from(text.slice(0, cursor));
    const after = Array.from(text.slice(cursor));
    const over = max > 0 ? before.length + after.length - max : 0;
    if (over <= 0)
        return [text, cursor];
    const head = before.slice(0, Math.max(0, before.length - over)).join("");
    return [head + after.slice(0, max - Array.from(head).length).join(""), head.length];
}

function shortened(text) {
    return Array.from(text).slice(0, -1).join("");
}

// TextEdit gives line and paragraph separators
function lineText(text) {
    return text.replace(/\r\n|[\r\u2028\u2029]/g, "\n");
}

function filled(text) {
    return text === "" ? [] : [text];
}

function sameValues(a, b) {
    return a.length === b.length && a.every(value => b.includes(value));
}

// The paper of a page is white, so a tint that is nearly white gives way to the stronger color.
function tint(pale, strong) {
    return 0.299 * pale.r + 0.587 * pale.g + 0.114 * pale.b < 0.85 ? pale : strong;
}

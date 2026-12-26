.pragma library

// The backend gives and takes a path as it is, or as its file:// address when its bytes aren't UTF-8. Paths are compared
// as text, so an address made here has to be spelled exactly as the backend spells it, which is how GLib does.

const SCHEME = "file://";
const ESCAPE = /%[0-9a-f]{2}/gi;
const BROKEN_ESCAPE = /%(?![0-9a-f]{2})/i;
const KEPT = /[a-z0-9!$&'()*+,\-./:=@_~]/i;
const NOT_KEPT = /[^a-z0-9!$&'()*+,\-./:=@_~%]+/gi;

// null for bytes that aren't UTF-8
function decoded(escaped) {
    // Half of a UTF-16 pair isn't, but QML's decodeURIComponent takes it.
    if (/%ED%[AB]/i.test(escaped))
        return null;
    try {
        return decodeURIComponent(escaped);
    } catch (error) {
        return null;
    }
}

// Qt shows an address partly decoded, and leaves some characters as the other program wrote them.
function respelled(address) {
    return address.replace(ESCAPE, escape => {
        const character = String.fromCharCode(parseInt(escape.slice(1), 16));
        return KEPT.test(character) ? character : escape.toUpperCase();
    }).replace(NOT_KEPT, encodeURIComponent);
}

// "" for what isn't exactly one file on this machine. A bare ? or # would cut the path off, which can name another file,
// and an escaped slash can't be part of a name.
function fromUrl(url) {
    if (!url.startsWith(SCHEME + "/") || /[?#]|%00|%2F/i.test(url) || BROKEN_ESCAPE.test(url))
        return "";
    const address = respelled(url);
    return decoded(address.slice(SCHEME.length)) ?? address;
}

// One � for each byte that is no text, as in the names the backend sends.
function readable(escaped) {
    let text = "";
    while (escaped !== "") {
        let size = 4;
        let part = decoded(escaped.slice(0, 3 * size));
        while (part === null && size > 1)
            part = decoded(escaped.slice(0, 3 * --size));
        text += part ?? "�";
        escaped = escaped.slice(3 * size);
    }
    return text;
}

// For display only: the text may be the path of another file.
function shown(path) {
    return path.startsWith(SCHEME) ? path.slice(SCHEME.length).replace(/(%[0-9a-f]{2})+/gi, readable) : path;
}

function baseName(path) {
    const text = shown(path);
    return text.slice(text.lastIndexOf("/") + 1);
}

function folderOf(path) {
    const folder = path.slice(0, path.lastIndexOf("/"));
    return (path.startsWith(SCHEME) ? fromUrl(folder) : folder) || "/";
}

.pragma library

// The words of the question before redacting. Each comes from the answer of redact.check. tr is I18n.tr.

// names longer than this are counted instead of listed
var mostNamed = 5;

function suggestedName(name, untitled, tr) {
    const stem = (name || untitled).replace(/\.pdf$/i, "");
    const mark = " (" + tr("redacted", "part of the suggested file name") + ")";
    return (stem.endsWith(mark) ? stem : stem + mark) + ".pdf";
}

function title(areas, tr) {
    return areas === 1 ? tr("Remove 1 marked area?", "title of a question") : tr("Remove %1 marked areas?", "title of a question").arg(areas);
}

function listed(items, tr) {
    if (items.length < 2)
        return items.join("");
    return tr("%1 and %2", "the last two of a list").arg(items.slice(0, -1).join(", ")).replace("%2", items[items.length - 1]);
}

function pictures(numbers, tr) {
    if (numbers.length === 1)
        return tr("Page %1 becomes a picture.", "before redacting").arg(numbers[0]);
    if (numbers.length > mostNamed)
        return tr("%1 pages become pictures.", "before redacting").arg(numbers.length);
    return tr("Pages %1 become pictures.", "before redacting").arg(listed(numbers, tr));
}

// What no search reaches stays unseen, so it is said.
function unredacted(found, tr) {
    if (found.attachments && found.layers)
        return tr("Attachments and hidden layers aren't redacted.", "before redacting");
    if (found.attachments)
        return tr("Attachments aren't redacted.", "before redacting");
    return found.layers ? tr("Hidden layers aren't redacted.", "before redacting") : "";
}

// Where a removed word can still be, by the values of stays.found. A new one is a new line here.
var places = {
    "properties": tr => tr("the document properties", "where a removed word still is"),
    "contents": tr => tr("the table of contents", "where a removed word still is"),
    "attachments": tr => tr("an attachment", "where a removed word still is"),
    "layers": tr => tr("a layer name", "where a removed word still is"),
    "scripts": tr => tr("a built-in program", "where a removed word still is"),
    "fields": tr => tr("a form field or signature", "where a removed word still is"),
    "comments": tr => tr("a comment", "where a removed word still is"),
    "links": tr => tr("a link", "where a removed word still is"),
    "labels": tr => tr("the page numbering", "where a removed word still is"),
    "tags": tr => tr("the text for screen readers", "where a removed word still is"),
    "other": tr => tr("another part of the file", "where a removed word still is")
};

// places beyond these are only counted
var mostPlaces = 3;

// places in words, many of them counted
function placeList(found, tr) {
    const elsewhere = tr => tr("another part of the file", "where a removed word still is");
    let named = found.map(place => (places[place] ?? elsewhere)(tr));
    if (named.length > mostPlaces) {
        const more = named.length - mostPlaces;
        named = named.slice(0, mostPlaces).concat(more === 1 ? tr("1 more place", "where a removed word still is") : tr("%1 more places", "where a removed word still is").arg(more));
    }
    return listed(named, tr);
}

function pageNumbers(ids, numbers) {
    return [...new Set(ids.map(id => numbers[id]).filter(number => number !== undefined))].sort((a, b) => a - b);
}

// from this many on, pages are counted
var countedPages = 3;

// Where else what is marked is: on pages with the same picture (alsoOn) or text (stays.pages), and in stays.found.
function stillThere(check, numbers, tr) {
    const pictures = check.alsoOn ?? [];
    const texts = check.stays.pages ?? [];
    const found = check.stays.found;
    const pages = pageNumbers(pictures.concat(texts), numbers);
    const where = [];
    if (pages.length >= countedPages) {
        const marked = pageNumbers(check.pages.map(page => page.page), numbers);
        const others = !pages.some(number => marked.includes(number));
        where.push((others ? tr("on %1 other pages", "where marked content still is") : tr("on %1 pages", "where marked content still is")).arg(pages.length));
    } else if (pages.length > 0) {
        where.push((pages.length === 1 ? tr("on page %1", "where marked content still is") : tr("on pages %1", "where marked content still is")).arg(listed(pages, tr)));
    }
    if (found.length > 0)
        where.push(tr("in %1", "where marked content still is, a list of places follows").arg(placeList(found, tr)));
    if (where.length === 0)
        return "";
    let sentence = tr("The marked text is also %1.", "before redacting");
    if (pictures.length > 0)
        sentence = texts.length > 0 || found.length > 0 ? tr("What is marked is also %1.", "before redacting") : tr("The marked picture is also %1.", "before redacting");
    return sentence.arg(listed(where, tr));
}

// more page numbers than this are shortened to the first three
var mostPages = 4;

function pageList(ids, numbers, tr) {
    const found = pageNumbers(ids, numbers);
    const text = found.length > mostPages ? tr("%1 and %2 more", "page numbers, then how many more pages").arg(found.slice(0, 3).join(", ")).replace("%2", found.length - 3) : listed(found, tr);
    return {
        "count": found.length,
        "text": text
    };
}

// Why a redaction is refused when the user can do something about it, or empty. documentPages are those of the document.
function partlyShown(answer, documentPages, tr) {
    if (answer?.reason !== "partlyShown")
        return "";
    const numbers = {};
    documentPages.forEach((page, i) => numbers[page[0]] = i + 1);
    const pages = pageList(answer.pages, numbers, tr);
    if (pages.count === 0)
        return "";
    return (pages.count === 1 ? tr("Page %1 has the same picture but shows only part of it. Mark it there too, or delete that page.", "why redacting is refused") : tr("Pages %1 have the same picture but show only part of it. Mark it there too, or delete those pages.", "why redacting is refused")).arg(pages.text);
}

// check is the answer of redact.check, numbers maps the id of a page to its number. Each line is {text, warning}.
function lines(check, numbers, tr) {
    const said = [tr("This can't be undone after saving.", "before redacting")];
    const changed = pageNumbers(check.pages.filter(page => page.picture).map(page => page.page), numbers);
    if (changed.length > 0)
        said.push(pictures(changed, tr));
    if (check.fields > 0)
        said.push(check.fields === 1 ? tr("1 form field loses its value.", "before redacting") : tr("%1 form fields lose their value.", "before redacting").arg(check.fields));
    if (check.results > 0)
        said.push(check.results === 1 ? tr("1 calculated result stays.", "before redacting") : tr("%1 calculated results stay.", "before redacting").arg(check.results));
    const kept = unredacted(check.stays, tr);
    if (kept !== "")
        said.push(kept);
    const out = said.map(text => ({
                "text": text,
                "warning": false
            }));
    const still = stillThere(check, numbers, tr);
    if (still !== "")
        out.push({
            "text": still,
            "warning": true
        });
    return out;
}

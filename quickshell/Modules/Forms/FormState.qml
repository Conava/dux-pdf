pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.Services
import "FormLogic.js" as Logic

// The field that has the keyboard and what is typed into it. The document changes only through form.fill and form.reset.
Singleton {
    id: root

    property var view: null
    readonly property PdfDocument document: view?.document ?? null

    // {document, life, page, field, original, fresh, place}; place is where it was clicked, in logical pixels of the field
    property var current: null
    property string text: ""
    property var chosen: []
    // the menu of a drop-down while it is open
    property var menu: null

    // What the document doesn't show yet, by document and field: {document, page, id, values, done}
    property var pending: ({})
    // the same for values that the backend didn't take
    property var refused: ({})
    // what choices offer, by document and field
    property var offered: ({})
    // the field that had the keyboard last, which Tab goes on from
    property var last: null
    property int seeking: 0
    // saving finishes what is typed, but the field stays open
    property bool keeping: false
    // while saving has a dialog up, which has the keyboard only for a while
    property bool held: false

    // Paper is white in both themes. These stand out on it in both.
    readonly property color paper: "#ffffff"
    readonly property color ring: Style.isLightMode ? Style.primary : Theme.inversePrimary
    readonly property color tint: Style.withAlpha(Logic.tint(Style.isLightMode ? Theme.inversePrimary : Style.primary, ring), 0.34)
    readonly property color alarm: Style.isLightMode ? Style.error : Style.errorContainer

    signal clicked(string page, string id)
    // for what a push button does that the window does
    signal runRequested(string command)

    readonly property bool typed: current !== null && ["text", "list"].includes(current.field.type) || current?.field.editable === true

    function keyOf(source: PdfDocument, id: string): string {
        return `${source.docId}:${id}`;
    }

    function isCurrent(page: string, id: string): bool {
        return current !== null && current.document === document && current.page === page && current.field.id === id;
    }

    function options(id: string): var {
        return document ? offered[keyOf(document, id)] ?? [] : [];
    }

    function labelOf(source: PdfDocument, id: string, value: string): string {
        return offered[keyOf(source, id)]?.find(option => option.export === value)?.label ?? value;
    }

    // as the user sees it now, which the document may not have yet
    function valuesOf(field: var): var {
        const key = document ? keyOf(document, field.id) : "";
        // what is typed in the open field; a button shows the field as it was just read
        if (typed && current.document === document && current.field.id === field.id)
            return currentValues();
        return pending[key]?.values ?? refused[key]?.values ?? field.values;
    }

    function currentValues(): var {
        const field = current.field;
        if (field.type === "text")
            return Logic.filled(Logic.lineText(text));
        if (!field.editable)
            return chosen;
        // the value that goes with the text: of the option that was picked, else of the first with this label
        const typed = Logic.lineText(text);
        // the field's document, which may not be the shown one anymore
        const all = offered[keyOf(current.document, field.id)] ?? [];
        const option = current.picked?.label === typed ? current.picked : all.find(option => option.label === typed);
        return option?.export ? [option.export] : Logic.filled(typed);
    }

    function textOf(source: PdfDocument, field: var, values: var): string {
        const value = values[0] ?? "";
        return field.editable ? labelOf(source, field.id, value) : value;
    }

    function fetchOptions(field: var, then: var): void {
        const source = document;
        const key = keyOf(source, field.id);
        source.request("form.options", {
            "id": field.id
        }, answer => {
            if (!answer.ok)
                return;
            offered = Object.assign({}, offered, {
                [key]: answer.options
            });
            then?.();
        });
    }

    // place is where it was clicked, null for the keyboard
    function open(page: string, field: var, place: var): void {
        if (isCurrent(page, field.id))
            return;
        commit();
        seeking++;
        const source = document;
        const key = keyOf(source, field.id);
        const values = pending[key]?.values ?? refused[key]?.values ?? field.values;
        chosen = values;
        text = textOf(source, field, values);
        current = {
            "document": source,
            "life": source.life,
            "page": page,
            "field": field,
            "original": textOf(source, field, pending[key]?.values ?? field.values),
            "fresh": true,
            "place": place,
            "picked": null
        };
        last = {
            "document": source,
            "page": page,
            "id": field.id
        };
        if (field.type === "list" || field.type === "dropdown") {
            const opened = current;
            fetchOptions(field, () => {
                // the label replaces the export value, unless something was typed meanwhile
                if (current !== opened || !field.editable || text !== (values[0] ?? ""))
                    return;
                text = textOf(source, field, values);
                current.original = textOf(source, field, pending[key]?.values ?? field.values);
            });
        }
    }

    // whether what is in the open field differs from what the document has or will have
    function changed(): bool {
        if (!current || current.life.over)
            return false;
        if (current.field.type === "list")
            return !Logic.sameValues(chosen, pending[keyOf(current.document, current.field.id)]?.values ?? current.field.values);
        return typed && Logic.lineText(text) !== Logic.lineText(current.original);
    }

    // sends what was typed; the field stays open
    function apply(): void {
        if (changed()) {
            const values = currentValues();
            const before = current.original;
            current.original = Logic.lineText(text);
            // given back if the edit is refused, or leaving the field would forget the text
            send(current.document, current.page, current.field.id, values).before = before;
        } else if (typed && current) {
            forgetRefused(keyOf(current.document, current.field.id));
        }
    }

    // From the menu of an editable drop-down. Two options can have one label, so the value goes with it.
    function pickEditable(value: string): void {
        const before = changed() ? null : pending[keyOf(document, current.field.id)]?.values ?? current.field.values;
        text = labelOf(document, current.field.id, value);
        current.picked = {
            "label": text,
            "export": value
        };
        current.original = text;
        if (!before || !Logic.sameValues(before, [value]))
            send(current.document, current.page, current.field.id, currentValues());
    }

    function commit(): void {
        if (!current)
            return;
        (Qt.inputMethod as InputMethod)?.commit();
        menu?.close();
        apply();
        current = null;
    }

    // Enter and Escape give the keyboard back to the pages
    function leave(): void {
        commit();
        view?.forceActiveFocus();
    }

    // drops what was typed
    function dismiss(): bool {
        if (menu) {
            menu.close();
            return true;
        }
        if (!current)
            return false;
        forgetRefused(keyOf(current.document, current.field.id));
        current = null;
        view?.forceActiveFocus();
        return true;
    }

    function choose(page: string, field: var, values: var): void {
        send(document, page, field.id, values);
    }

    function toggle(page: string, field: var): void {
        const values = valuesOf(field);
        const next = Logic.toggled(field, values);
        if (!Logic.sameValues(next, values))
            choose(page, field, next);
    }

    // the click on a push button that does something
    function push(field: var): void {
        commit();
        if (field.press !== "reset") {
            runRequested(field.press);
            return;
        }
        const source = document;
        const life = source.life;
        source.edit({
            "type": "form.reset",
            "id": field.id
        }, answer => {
            if (life.over)
                return;
            if (answer.ok) {
                // what wasn't taken no longer lies over its field
                refused = Object.keys(refused).filter(key => refused[key].document === source).reduce(without, refused);
                return;
            }
            if (answer.code !== "CANCELED")
                ToastService.show(I18n.tr("Couldn't make the change", "toast"));
        });
    }

    function forgetRefused(key: string): void {
        if (refused[key])
            refused = without(refused, key);
    }

    function without(map: var, key: string): var {
        const next = Object.assign({}, map);
        delete next[key];
        return next;
    }

    function send(source: PdfDocument, page: string, id: string, values: var): var {
        const key = keyOf(source, id);
        const life = source.life;
        const entry = {
            "document": source,
            "page": page,
            "id": id,
            "values": values,
            "done": false
        };
        forgetRefused(key);
        pending = Object.assign({}, pending, {
            [key]: entry
        });
        source.edit({
            "type": "form.fill",
            "id": id,
            "values": values
        }, answer => {
            // a newer value is on its way
            if (life.over || pending[key] !== entry)
                return;
            if (answer.ok) {
                entry.done = true;
                pending = Object.assign({}, pending);
                return;
            }
            pending = without(pending, key);
            if (answer.code === "CANCELED")
                return;
            if (entry.before !== undefined && current?.document === source && current.field.id === id)
                current.original = entry.before;
            refused = Object.assign({}, refused, {
                [key]: entry
            });
            ToastService.show(answer.code === "UNENCODABLE" ? I18n.tr("No font has one of the characters", "toast after a text box couldn't be saved") : I18n.tr("Couldn't make the change", "toast"));
        });
        return entry;
    }

    // The pages show the document again for finished values, those of one page or with "" all of them.
    function settle(page: string): void {
        const done = Object.keys(pending).filter(key => pending[key].done && (page === "" || pending[key].document === document && pending[key].page === page));
        if (done.length > 0)
            pending = done.reduce(without, pending);
    }

    function unsent(source: PdfDocument): bool {
        return current?.document === source && changed() || Object.values(pending).some(entry => entry.document === source && !entry.done) || Object.values(refused).some(entry => entry.document === source);
    }

    // for the draft that a crash brings back
    function unfinished(source: PdfDocument): var {
        if (current?.document !== source || !changed())
            return [];
        return [
            {
                "type": "form.fill",
                "id": current.field.id,
                "values": currentValues()
            }
        ];
    }

    function forget(source: PdfDocument): void {
        if (current?.document === source)
            current = null;
        const others = map => Object.keys(map).filter(key => key.startsWith(source.docId + ":")).reduce(without, map);
        pending = others(pending);
        refused = others(refused);
        offered = others(offered);
    }

    function canFill(): bool {
        return document !== null && document.ready && document.canFill && document.form === "fields";
    }

    function show(page: string, field: var): void {
        view.ensureVisible(page, field.rect);
        open(page, field, null);
    }

    // Tab from the open field. The end of the document holds on to it.
    function move(by: int): void {
        if (!current)
            return;
        const page = current.page;
        const fields = view.overlays[page]?.fields ?? [];
        const next = Logic.step(fields, current.field.id, by);
        if (next)
            show(page, next);
        else
            seek((view.indexById[page] ?? 0) + by, by);
    }

    // Tab while no field is open
    function enter(by: int): bool {
        if (current || !canFill())
            return false;
        const page = last?.document === document && view.inView(last.page) ? last.page : "";
        const next = page ? Logic.step(view.overlays[page]?.fields ?? [], last.id, by) : null;
        if (next)
            show(page, next);
        else
            seek(page ? view.indexById[page] + by : view.currentPage, by, () => leaveForm(by));
        return true;
    }

    // Tab goes on where no field follows
    function leaveForm(by: int): void {
        const item = view.Window.activeFocusItem;
        item?.nextItemInFocusChain(by > 0)?.forceActiveFocus(by > 0 ? Qt.TabFocusReason : Qt.BacktabFocusReason);
    }

    // past is called when there is no field from this page on
    function seek(index: int, by: int, past: var): void {
        const source = document;
        const page = source?.pages[index]?.[0];
        if (page === undefined) {
            past?.();
            return;
        }
        const asked = ++seeking;
        source.request("page.info", {
            "page": page
        }, answer => {
            if (asked !== seeking || source !== document || !answer.ok)
                return;
            const found = Logic.edge(answer.fields, by);
            if (found)
                show(page, found);
            else
                seek(index + by, by, past);
        });
    }

    onDocumentChanged: {
        commit();
        seeking++;
    }

    Connections {
        target: root.document
        function onFinishRequested() {
            // what comes now, like undo, may change what was filled in before
            root.settle("");
            // only a text field, where apply() knows what was already sent
            if (root.keeping && root.current?.field.type === "text") {
                (Qt.inputMethod as InputMethod)?.commit();
                root.apply();
            } else {
                root.commit();
            }
        }
        function onPagesChanged() {
            const what = root.current;
            if (!what || root.document.pages.some(page => page[0] === what.page))
                return;
            // kept for when undo brings the page back
            if (root.changed()) {
                const key = root.keyOf(what.document, what.field.id);
                root.refused = Object.assign({}, root.refused, {
                    [key]: {
                        "document": what.document,
                        "page": what.page,
                        "id": what.field.id,
                        "values": root.currentValues()
                    }
                });
            }
            root.current = null;
        }
    }

    Connections {
        target: Documents
        function onPointerToolChanged() {
            root.commit();
        }
    }

    Connections {
        target: root.view
        // a click beside the fields, also after the open one scrolled away
        function onActiveFocusChanged() {
            if (root.view.activeFocus)
                root.commit();
        }
    }
}

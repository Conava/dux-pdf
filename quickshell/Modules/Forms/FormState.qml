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

    // {document, life, page, field, original, fresh, place, ahead, appends, over, going}
    // place: where it was clicked, in logical pixels of the field
    // ahead: what was typed before its editor was there; appends: that goes behind the text and not over it
    // over: what was typed once it was full, which is for the next field
    // going: while the pages scroll to it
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
    // 1 or -1 while a page after or before is asked for its fields
    property int crossing: 0
    // {origin, places, asked, arriving, ahead, over} while an undo or redo that came from the open field origin isn't
    // answered yet: what it changed, whether the pages still scroll there, and what was typed meanwhile
    property var returning: null
    // has the keyboard while the open field, or the one to return to, isn't there yet
    property TextInput early: null
    // saving finishes what is typed, but the field stays open
    property bool keeping: false
    // while saving has a dialog up, which has the keyboard only for a while
    property bool held: false

    // Paper is white in both themes. These stand out on it in both.
    readonly property color paper: "#ffffff"
    readonly property color ring: Style.isLightMode ? Style.primary : Theme.inversePrimary
    readonly property color tint: Style.withAlpha(Logic.tint(Style.isLightMode ? Theme.inversePrimary : Style.primary, ring), tintStrength)
    readonly property color pressedTint: Style.withAlpha(ring, tintStrength)
    readonly property real tintStrength: 0.34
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

    // with what was typed before the field had its editor, as it will be there
    function typedText(): string {
        if (current.ahead === "")
            return Logic.lineText(text);
        const start = current.appends ? text : "";
        const most = Logic.limit(current.field);
        const all = start + current.ahead;
        return Logic.lineText(Logic.limited(all, all.length, most > 0 ? Math.max(most, Array.from(start).length) : 0)[0]);
    }

    function currentValues(): var {
        const field = current.field;
        if (field.type === "text")
            return Logic.filled(typedText());
        if (!field.editable)
            return chosen;
        // the value that goes with the text: of the option that was picked, else of the first with this label
        const typed = typedText();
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
    function open(page: string, field: var, place: var, ahead: string): void {
        if (isCurrent(page, field.id))
            return;
        commit();
        stopSeeking();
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
            "ahead": ahead,
            // an undo that leads back to a longer text is no reason to type over it
            "appends": returning !== null && !place && !Logic.holdsOne(field),
            "over": "",
            "going": false,
            "picked": null
        };
        returning = null;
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
        return typed && typedText() !== Logic.lineText(current.original);
    }

    // sends what was typed; the field stays open
    function apply(): void {
        if (changed()) {
            const values = currentValues();
            const before = current.original;
            current.original = typedText();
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
        if (returning) {
            stayAway();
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

    function show(page: string, field: var, ahead: string): void {
        view.ensureVisible(page, field.rect);
        open(page, field, null, ahead);
        current.going = !view.resting;
        if (!current.fresh || !typed)
            return;
        catchKeys();
    }

    // Tab from the open field. The end of the document holds on to it.
    function move(by: int): void {
        if (current)
            beside(by, (page, field) => show(page, field, by > 0 ? current.over : ""));
    }

    // Backspace and Delete where the open field has nothing for them: they go on in the one beside it if that is for one
    // character too.
    function eraseBeside(by: int): void {
        if (!current || crossing !== 0)
            return;
        beside(by, (page, field) => {
            if (!Logic.holdsOne(field) || Array.from(valuesOf(field)[0] ?? "").length > 1)
                return;
            show(page, field, "");
            text = "";
        });
    }

    function beside(by: int, then: var): void {
        const from = current;
        const page = from.page;
        const next = Logic.step(view.overlays[page]?.fields ?? [], from.field.id, by);
        if (next)
            then(page, next);
        else
            seek((view.indexById[page] ?? 0) + by, by, stopSeeking, (page, field) => {
                // it may have been left meanwhile
                if (current === from)
                    then(page, field);
            });
    }

    function stepOf(event: var): string {
        if (!(event.modifiers & Qt.ControlModifier) || event.modifiers & Qt.AltModifier)
            return "";
        const shift = (event.modifiers & Qt.ShiftModifier) !== 0;
        if (event.key === Qt.Key_Z)
            return shift ? "redo" : "undo";
        return event.key === Qt.Key_Y && !shift ? "redo" : "";
    }

    // Undo and redo in the open field, or after another step from one. A digit that was just typed is in the field
    // before, so what this one has nothing of its own for is a step of the document. editor is null for a field without
    // text.
    function takesStep(event: var, editor: var): bool {
        const step = stepOf(event);
        const from = current ?? returning;
        if (step === "" || !from)
            return false;
        const kept = ["over", "ahead"].find(kept => from[kept] !== "");
        if (kept) {
            if (step === "undo")
                from[kept] = Logic.shortened(from[kept]);
            return true;
        }
        if (editor && (step === "undo" ? editor.canUndo : editor.canRedo))
            return false;
        // what was typed in a longer field comes first
        if (editor && current && !Logic.holdsOne(current.field) && (changed() || editor.canUndo || editor.canRedo))
            return false;
        if (step === "undo" ? document.canUndo || unsent(document) : document.canRedo) {
            const origin = returning?.origin ?? {
                "page": current.page,
                "id": current.field.id
            };
            commit();
            returning = {
                "origin": origin,
                "ahead": "",
                "over": "",
                "places": []
            };
            catchKeys();
            runRequested(step);
            Qt.callLater(comeBack);
        }
        return true;
    }

    // Once all steps are done, the field whose text the last one changed gets the keyboard, else the one that was open.
    function comeBack(): void {
        const step = returning;
        if (!step || step.asked || document.busy)
            return;
        step.asked = true;
        const seen = step.places.filter(place => view.canSee(place));
        const places = (seen.length > 0 ? seen : step.places).filter(place => place.rect);
        if (places.length === 0) {
            backToOrigin();
            return;
        }
        const page = places[0].page;
        reopen(page, fields => Logic.textAt(fields, places.filter(place => place.page === page)), backToOrigin);
    }

    function backToOrigin(): void {
        // the pages may still be on their way to what the step changed
        returning.arriving = !view.resting;
        if (returning.arriving)
            return;
        const origin = returning.origin;
        reopen(origin.page, fields => fields.find(field => field.id === origin.id && Logic.takesInput(field) && view.canSee({
                    "page": origin.page,
                    "rect": field.rect
                })), stayAway);
    }

    // Asks for the page, since its overlay may still have the values from before the step.
    function reopen(page: string, find: var, otherwise: var): void {
        const step = returning;
        const source = document;
        source.request("page.info", {
            "page": page
        }, answer => {
            if (returning !== step || source !== document)
                return;
            const field = answer.ok && canFill() ? find(answer.fields) : null;
            if (!field) {
                otherwise();
                return;
            }
            const key = keyOf(source, field.id);
            if (pending[key]?.done)
                pending = without(pending, key);
            show(page, field, step.ahead);
        });
    }

    function stayAway(): void {
        returning = null;
        view.forceActiveFocus();
    }

    function catchKeys(): void {
        if (!early)
            early = catcher.createObject(view);
        early.forceActiveFocus();
    }

    // Tab while no field is open
    function enter(by: int): bool {
        if (current || !canFill())
            return false;
        const page = last?.document === document && view.inView(last.page) ? last.page : "";
        const next = page ? Logic.step(view.overlays[page]?.fields ?? [], last.id, by) : null;
        if (next)
            show(page, next, "");
        else
            seek(page ? view.indexById[page] + by : view.currentPage, by, () => leaveForm(by), (page, field) => show(page, field, ""));
        return true;
    }

    // Tab goes on where no field follows
    function leaveForm(by: int): void {
        const item = view.Window.activeFocusItem;
        item?.nextItemInFocusChain(by > 0)?.forceActiveFocus(by > 0 ? Qt.TabFocusReason : Qt.BacktabFocusReason);
    }

    function goOn(): void {
        if (current?.going)
            view.ensureVisible(current.page, current.field.rect);
    }

    function stopSeeking(): void {
        seeking++;
        crossing = 0;
        if (current)
            current.over = "";
    }

    // then is called with the page and the field, and past when there is no field from this page on
    function seek(index: int, by: int, past: var, then: var): void {
        const source = document;
        const page = source?.pages[index]?.[0];
        if (page === undefined) {
            past();
            return;
        }
        const asked = ++seeking;
        crossing = by;
        source.request("page.info", {
            "page": page
        }, answer => {
            if (asked !== seeking || source !== document)
                return;
            crossing = 0;
            if (!answer.ok) {
                stopSeeking();
                return;
            }
            const found = Logic.edge(answer.fields, by);
            if (found)
                then(page, found);
            else
                seek(index + by, by, past, then);
        });
    }

    onDocumentChanged: {
        commit();
        stopSeeking();
        returning = null;
    }

    Component {
        id: catcher

        TextInput {
            id: waiting

            width: 0
            opacity: 0
            enabled: root.current !== null || root.returning !== null
            Accessible.ignored: true
            onActiveFocusChanged: {
                // later, since focus also leaves while the window has none
                if (!activeFocus)
                    Qt.callLater(() => {
                        if (root.returning && !root.early?.activeFocus && root.view?.Window.active)
                            root.returning = null;
                    });
            }
            onTextChanged: {
                if (text === "")
                    return;
                const waits = root.current ?? root.returning;
                if (waits)
                    waits.ahead += text;
                text = "";
            }
            Keys.onPressed: event => {
                if (root.takesStep(event, waiting)) {
                    event.accepted = true;
                    return;
                }
                const waits = root.current ?? root.returning;
                if (event.key === Qt.Key_Backspace && waits)
                    waits.ahead = Logic.shortened(waits.ahead);
                // Tab and Enter would leave the field before it is there
                event.accepted = event.text < " " && !(event.modifiers & Qt.ControlModifier);
            }
        }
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
        function onStepped(places) {
            if (root.returning)
                root.returning.places = places;
        }
        function onBusyChanged() {
            if (root.returning)
                Qt.callLater(root.comeBack);
        }
        function onPagesChanged() {
            const what = root.current;
            if (!what)
                return;
            if (root.document.pages.some(page => page[0] === what.page)) {
                // the answer to what was filled in before ends the scrolling
                if (what.going)
                    Qt.callLater(root.goOn);
                return;
            }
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
            root.returning = null;
        }
    }

    Connections {
        target: root.view
        function onRestingChanged() {
            if (!root.view.resting)
                return;
            if (root.current)
                root.current.going = false;
            if (root.returning?.arriving)
                root.backToOrigin();
        }
        // a click beside the fields, also after the open one scrolled away
        function onActiveFocusChanged() {
            if (root.view.activeFocus)
                root.commit();
        }
    }
}

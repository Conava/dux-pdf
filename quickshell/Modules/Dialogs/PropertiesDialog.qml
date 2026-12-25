pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets
import qs.Services
import "PropertyFormat.js" as Format

OverlayDialog {
    id: root

    property PdfDocument document: null
    property bool editable: false
    property bool applying: false
    property var meta: ({})
    property var facts: []
    property var before: ({})

    readonly property bool edited: {
        if (!shown || !editable)
            return false;
        for (let i = 0; i < rows.count; i++) {
            if (row(i)?.text !== before[fields[i].key])
                return true;
        }
        return false;
    }

    readonly property var fields: [
        {
            "key": "title",
            "label": I18n.tr("Title", "document property")
        },
        {
            "key": "author",
            "label": I18n.tr("Author", "document property")
        },
        {
            "key": "subject",
            "label": I18n.tr("Subject", "document property")
        },
        {
            "key": "keywords",
            "label": I18n.tr("Keywords", "document property")
        }
    ]

    readonly property real labelWidth: Math.ceil(Math.max(...fields.concat(facts).map(entry => labelFont.advanceWidth(entry.label))))

    readonly property FontMetrics _labelFont: FontMetrics {
        id: labelFont

        font.pixelSize: Style.fontSizeMedium
        font.family: Style.fontFor("ui")
        font.weight: Style.fontWeightFor("ui")
    }

    function openFor(document: PdfDocument): void {
        document.request("doc.properties", null, answer => {
            if (visible)
                return;
            if (!answer.ok) {
                ToastService.show(I18n.tr("Couldn't read the properties", "toast"));
                return;
            }
            root.document = document;
            editable = document.editing;
            applying = false;
            meta = answer.meta;
            facts = describe(answer.file);
            open();
            for (let i = 0; i < rows.count; i++)
                row(i).text = meta[fields[i].key];
            before = typed();
            if (editable)
                row(0).forceActiveFocus();
        });
    }

    function finish(): void {
        if (editable && shown)
            apply();
        else
            close();
    }

    function row(index: int): PropertyRow {
        return rows.itemAt(index) as PropertyRow;
    }

    function typed(): var {
        const values = {};
        for (let i = 0; i < rows.count; i++)
            values[fields[i].key] = row(i).text;
        return values;
    }

    function describe(file: var): var {
        const size = Format.pageSize(file.pageSize);
        const measures = I18n.tr("%1 × %2 mm", "page size").arg(size.width).arg(size.height);
        const saved = file.path !== "";
        const yes = I18n.tr("Yes", "value of a document property");
        const found = [];
        const add = (label, value) => {
            if (value)
                found.push({
                    "label": label,
                    "value": value
                });
        };
        add(I18n.tr("Name", "document property"), document.title);
        if (saved)
            add(I18n.tr("Location", "document property"), AppPaths.shortenHome(file.path.slice(0, file.path.lastIndexOf("/")) || "/"));
        add(I18n.tr("Pages", "document property"), String(file.pages));
        add(I18n.tr("Page size", "document property"), size.name ? I18n.tr("%1, %2", "name of a paper size and its measures").arg(size.name).arg(measures) : measures);
        if (saved)
            add(I18n.tr("Size", "document property"), Qt.locale().formattedDataSize(file.size, 1, Locale.DataSizeSIFormat));
        add(I18n.tr("PDF version", "document property"), file.version);
        add(I18n.tr("Producer", "document property"), file.producer);
        add(I18n.tr("Creator", "document property"), file.creator);
        add(I18n.tr("Created", "document property"), date(file.created));
        add(I18n.tr("Modified", "document property"), date(file.modified));
        add(I18n.tr("Encrypted", "document property"), file.encrypted ? yes : I18n.tr("No", "value of a document property"));
        add(I18n.tr("Not allowed", "document property: what the document forbids"), restrictions(file.permissions));
        if (file.signed)
            add(I18n.tr("Signed", "document property"), yes);
        return found;
    }

    function restrictions(permissions: var): string {
        const names = {
            "print": I18n.tr("Printing", "something a document forbids"),
            "copy": I18n.tr("Copying", "something a document forbids"),
            "change": I18n.tr("Editing", "something a document forbids"),
            "annotate": I18n.tr("Commenting", "something a document forbids")
        };
        return Object.keys(names).filter(name => !permissions[name]).map(name => names[name]).join(", ");
    }

    function date(stamp: string): string {
        const time = new Date(stamp);
        return isNaN(time) ? "" : time.toLocaleString(Qt.locale(), Locale.ShortFormat);
    }

    function apply(): void {
        if (!editable || applying)
            return;
        for (let i = 0; i < rows.count; i++)
            row(i).commitInputMethod();
        const changes = Format.changed(before, typed());
        if (Object.keys(changes).length === 0) {
            close();
            return;
        }
        applying = true;
        document.edit(Object.assign({
            "type": "meta.set"
        }, changes), answer => {
            applying = false;
            if (answer.ok)
                close();
            else if (answer.code !== "CANCELED")
                ToastService.show(I18n.tr("Couldn't change the properties", "toast"));
        });
    }

    title: I18n.tr("Properties", "title of a dialog")
    covered: document !== null && document.signatureWaiters !== null
    acceptEnabled: editable && !applying
    onAccepted: apply()
    onRejected: close()

    SettingsGroup {
        Repeater {
            id: rows

            model: root.fields

            PropertyRow {
                required property var modelData
                required property int index

                objectName: "property-" + modelData.key
                first: index === 0
                last: index === root.fields.length - 1
                editable: root.editable
                label: modelData.label
                labelWidth: root.labelWidth
                value: root.meta[modelData.key] ?? ""
            }
        }
    }

    SettingsGroup {
        Repeater {
            model: root.facts

            PropertyRow {
                required property var modelData

                label: modelData.label
                labelWidth: root.labelWidth
                value: modelData.value
            }
        }
    }

    actions: [
        DButton {
            objectName: "properties-close"
            variant: "text"
            text: root.editable ? I18n.tr("Cancel", "button") : I18n.tr("Close", "button")
            onClicked: root.rejected()
        },
        DButton {
            objectName: "properties-apply"
            visible: root.editable
            enabled: !root.applying
            text: I18n.tr("Apply", "button")
            onClicked: root.apply()
        }
    ]
}

pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Dialogs
import qs.Services
import qs.Widgets
import "GridLogic.js" as Logic

OverlayDialog {
    id: root

    property string fileName: ""
    property bool wrongPassword: false
    property int pageCount: 0
    property string note: ""

    readonly property bool asksPassword: pageCount === 0
    readonly property string range: choice.currentIndex === 0 ? "" : Logic.readRange(rangeField.text, pageCount)

    signal unlocked(string password)
    signal chosen(string range)
    signal canceled

    function ask(question: var): void {
        fileName = question.name;
        pageCount = question.count ?? 0;
        note = question.note ?? "";
        wrongPassword = question.wrong ?? false;
        choice.currentIndex = 0;
        rangeField.clear();
        passwordField.clear();
        open();
        if (asksPassword)
            passwordField.forceActiveFocus();
    }

    title: asksPassword ? I18n.tr("Password required", "title when a document is protected") : I18n.tr("Pages from PDF", "title of the dialog that inserts pages")
    supportingText: fileName
    acceptEnabled: asksPassword ? passwordField.text !== "" : choice.currentIndex === 0 || range !== ""
    onAccepted: {
        if (!opened || !acceptEnabled)
            return;
        close();
        if (asksPassword)
            unlocked(passwordField.text);
        else
            chosen(range);
        passwordField.clear();
    }
    onRejected: {
        close();
        canceled();
    }

    PasswordField {
        id: passwordField

        visible: root.asksPassword
        isError: root.wrongPassword && text === ""
        supportingText: isError ? I18n.tr("Wrong password", "error below a password field") : ""
    }

    DButtonGroup {
        id: choice

        visible: !root.asksPassword
        width: parent.width
        fillWidth: true
        model: [I18n.tr("All pages", "which pages to insert"), I18n.tr("Range", "which pages to insert")]
        currentIndex: 0
        onSelectionChanged: (index, selected) => {
            if (!selected)
                return;
            currentIndex = index;
            if (index === 1)
                rangeField.forceActiveFocus();
        }
    }

    DTextField {
        id: rangeField

        visible: !root.asksPassword
        width: parent.width
        outlined: true
        alwaysFloatLabel: true
        enabled: choice.currentIndex === 1
        isError: enabled && text !== "" && root.range === ""
        labelText: I18n.tr("Pages", "label of a field for a page range")
        placeholderText: "1-3, 5"
        supportingText: I18n.tr("1 to %1", "the page numbers a range can have").arg(root.pageCount)
        maximumLength: 1000
    }

    StyledText {
        width: parent.width
        visible: !root.asksPassword && root.note !== ""
        text: root.note
        wrapMode: Text.Wrap
        font.pixelSize: Style.fontSizeMedium
        color: Style.onSurfaceVariant
    }

    actions: [
        DButton {
            variant: "text"
            text: I18n.tr("Cancel", "button")
            onClicked: root.rejected()
        },
        DButton {
            objectName: "insert-accept"
            enabled: root.acceptEnabled
            text: root.asksPassword ? I18n.tr("Unlock", "button that opens a protected document") : I18n.tr("Insert", "button that adds pages")
            onClicked: root.accepted()
        }
    ]
}

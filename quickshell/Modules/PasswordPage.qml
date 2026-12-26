import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import qs.Widgets

MessagePage {
    id: root

    property PdfDocument document: null
    readonly property bool unlocked: document?.ready ?? false
    readonly property bool asking: document?.stage === "password"

    function submit(): void {
        if (field.text !== "" && !document.unlocking)
            document.load(field.text);
    }

    function takeFocus(): void {
        field.forceActiveFocus();
    }

    iconName: "lock"
    title: I18n.tr("Password required", "title when a document is protected")
    detail: {
        const title = document?.title ?? "";
        const name = document?.passwordName ?? "";
        return name === "" || name === title ? title : name + "\n" + I18n.tr("Inserted into %1", "below the name of a file that needs a password, %1 is the document it was inserted into").arg(title);
    }

    onVisibleChanged: {
        if (visible)
            takeFocus();
    }
    Component.onCompleted: {
        if (visible)
            takeFocus();
    }
    onDocumentChanged: field.clear()
    onUnlockedChanged: field.clear()
    // for another file than before
    onAskingChanged: {
        if (asking && !document.passwordWrong)
            field.clear();
    }

    PasswordField {
        id: field

        isError: root.document?.passwordWrong ?? false
        supportingText: isError ? I18n.tr("Wrong password", "error below a password field") : ""
        onAccepted: root.submit()
        onIsErrorChanged: {
            if (isError)
                selectAll();
        }
    }

    DButton {
        anchors.horizontalCenter: parent.horizontalCenter
        enabled: field.text !== "" && !busy
        busy: root.document?.unlocking ?? false
        text: I18n.tr("Unlock", "button that opens a protected document")
        onClicked: root.submit()
    }
}

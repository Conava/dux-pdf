import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import qs.Widgets

MessagePage {
    id: root

    property PdfDocument document: null
    readonly property bool unlocked: document?.ready ?? false

    function submit(): void {
        if (field.text !== "" && !document.unlocking)
            document.load(field.text);
    }

    function takeFocus(): void {
        field.forceActiveFocus();
    }

    iconName: "lock"
    title: I18n.tr("Password required", "title when a document is protected")
    detail: document?.title ?? ""

    onVisibleChanged: {
        if (visible)
            takeFocus();
    }
    onDocumentChanged: field.clear()
    onUnlockedChanged: field.clear()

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

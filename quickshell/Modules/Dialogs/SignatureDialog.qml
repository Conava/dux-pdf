import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// A request is {document, effect, method, proceed(), cancel()}. Exactly one of the two functions gets called.
OverlayDialog {
    id: root

    property var requests: []
    property string explanation: ""
    property bool breaks: false

    function ask(request: var): void {
        requests = [...requests, request];
        present();
    }

    function present(): void {
        if (visible || requests.length === 0)
            return;
        explanation = explain(requests[0]);
        breaks = requests[0].effect !== "copy";
        open();
    }

    function explain(request: var): string {
        if (request.effect === "copy")
            return I18n.tr("The copy won't be signed. The original stays as it is.", "question about a digital signature");
        switch (request.method) {
        case "doc.unlock":
            return I18n.tr("Removing the restrictions makes the signature invalid. It can't be restored.", "question about a digital signature");
        case "doc.save":
            return I18n.tr("Saving rewrites this file, which makes the signature invalid. It can't be restored.", "question about a digital signature");
        }
        return I18n.tr("This change makes the signature invalid. It can't be restored after saving.", "question about a digital signature");
    }

    function answer(agreed: bool): void {
        const request = requests[0];
        if (!opened || !request)
            return;
        requests = requests.slice(1);
        close();
        if (agreed)
            request.proceed();
        else
            request.cancel();
    }

    // Whatever opens meanwhile waits below it.
    z: 1
    title: I18n.tr("Break the digital signature?", "title of a question")
    supportingText: explanation
    // Enter alone doesn't break a signature
    acceptEnabled: false
    onRejected: answer(false)
    onClosed: present()

    actions: [
        DButton {
            objectName: "signature-cancel"
            variant: "text"
            text: I18n.tr("Cancel", "button")
            onClicked: root.answer(false)
        },
        DButton {
            objectName: "signature-continue"
            variant: root.breaks ? "tonal" : "filled"
            danger: root.breaks
            text: root.breaks ? I18n.tr("Break signature", "button") : I18n.tr("Continue", "button")
            onClicked: root.answer(true)
        }
    ]
}

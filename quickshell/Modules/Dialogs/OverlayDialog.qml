import QtQuick
import QtQuick.Controls
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Services
import qs.Widgets
import "../../DCommon/Common/FocusNavigation.js" as FocusNavigation

Popup {
    id: root

    property alias title: dialog.title
    property alias supportingText: dialog.supportingText
    property alias acceptEnabled: dialog.acceptEnabled
    property alias closeEnabled: dialog.closeEnabled
    default property alias content: dialog.content
    property alias actions: dialog.actions
    property bool covered: false
    // whether the button of a toast can be used while the dialog is open
    property bool toastActions: false
    property bool shown: false

    signal accepted
    signal rejected
    // a character that no field took
    signal characterEntered

    parent: Overlay.overlay
    width: parent?.width ?? 0
    height: parent?.height ?? 0
    padding: 0
    // the window's shortcuts work again while the dialog fades out
    modal: shown
    dim: false
    focus: true
    closePolicy: Popup.NoAutoClose
    background: null

    onAboutToShow: {
        holder.field = null;
        shown = true;
    }
    onAboutToHide: shown = false
    onOpened: takeFocus()

    // Enter must only press a button the user went to. The dialog remembers the button used last, and by itself it gives
    // focus that was taken away to its first button, which may be the one that gives something up.
    function takeFocus(): void {
        const window = contentItem.Window;
        if (!dialog.overlayOpen || (!inside(window.activeFocusItem) && FocusNavigation.keepsFocus(dialog, window.activeFocusItem)))
            return;
        if (holder.field?.visible && holder.field.enabled) {
            holder.field.forceActiveFocus();
            return;
        }
        dialog.forceActiveFocus();
        while (window.activeFocusItem !== dialog && inside(window.activeFocusItem))
            window.activeFocusItem.focus = false;
    }

    function inside(item: Item): bool {
        for (let at = item; at; at = at.parent) {
            if (at === dialog)
                return true;
        }
        return false;
    }

    // DDialog has its own entry. With one here, opened would turn true late.
    enter: null
    exit: Transition {
        PauseAnimation {
            duration: Style.reduceMotion ? 0 : Style.expressiveDurations.expressiveEffects
        }
    }

    contentItem: Item {
        id: holder

        readonly property Item focused: Window.activeFocusItem
        property Item field: null

        Keys.onPressed: event => {
            if (event.text >= " " && event.text !== "\x7f" && !event.isAutoRepeat)
                root.characterEntered();
        }
        onFocusedChanged: {
            if (root.inside(focused))
                field = focused instanceof TextInput ? focused : null;
            else if (focused && dialog.overlayOpen)
                Qt.callLater(root.takeFocus);
        }

        DDialog {
            id: dialog

            anchors.fill: parent
            embedded: false
            opened: root.shown && !root.covered
            maximumWidth: Style.fieldDefaultWidth * 2.4
            onAccepted: root.accepted()
            onRejected: root.rejected()
            onOverlayOpenChanged: {
                if (overlayOpen)
                    Qt.callLater(root.takeFocus);
            }
        }

        // The window's own toast is behind the dialog.
        Toast {
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.bottom: parent.bottom
            anchors.bottomMargin: Style.buttonHeightM + Style.spacingXL * 2
            message: ToastService.message
            actionLabel: root.toastActions ? ToastService.actionLabel : ""
            shown: ToastService.active && root.shown
            onActionTriggered: ToastService.runAction()
            onActionShown: ToastService.actionShown()
        }
    }
}

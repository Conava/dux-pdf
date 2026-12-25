pragma ComponentBehavior: Bound

import QtQuick
import qs.Modules.Edit

Item {
    id: root

    required property var view
    required property string pageId

    readonly property var page: parent
    readonly property real toView: view.pageScale / view.pixelRatio
    readonly property bool editing: EditState.active && (view.document?.editing ?? false) || EditState.only !== ""

    Component.onCompleted: EditState.view = view
    Component.onDestruction: {
        for (const draft of EditState.drafts) {
            if (draft.page === pageId && EditState.settled[draft.key])
                EditState.drop(draft.key);
        }
    }

    Loader {
        anchors.fill: parent
        active: root.editing || EditState.drafts.some(draft => draft.page === root.pageId)
        sourceComponent: PageDrafts {
            pageId: root.pageId
            toView: root.toView
            current: root.page.sets.length === 1
            selectionColor: root.view.selectionColor
        }
    }

    Loader {
        anchors.fill: parent
        active: root.editing
        sourceComponent: PageEditor {
            view: root.view
            pageId: root.pageId
            toView: root.toView
        }
    }
}

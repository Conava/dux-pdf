pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Modules.Edit
import qs.Services

Row {
    id: root

    property PdfDocument document: null
    property var selection: null
    readonly property bool editing: document?.editing ?? false

    signal done

    function mark(kind: string): void {
        const source = document;
        EditState.markup(kind, selection, editing ? null : answer => {
            if (answer.ok)
                EditState.offerUndo(source, I18n.tr("Highlighted", "toast"), answer.rev);
        });
        // a document that forbids changes asks about that first
        if (document.canEdit)
            done();
    }

    component Action: DIconButton {
        required property string kind

        objectName: "mark-" + kind
        focusPolicy: Qt.TabFocus
        iconName: AnnotationKinds.icon(kind)
        iconSize: Style.iconSizeMedium
        width: buttonSize
        tooltipText: AnnotationKinds.name(kind)
        onClicked: root.mark(kind)
    }

    Action {
        kind: "highlight"
    }

    Action {
        visible: root.editing
        kind: "underline"
    }

    Action {
        visible: root.editing
        kind: "strikeout"
    }

    DIconButton {
        objectName: "commentSelection"
        visible: root.editing
        focusPolicy: Qt.TabFocus
        iconName: AnnotationKinds.icon("note")
        iconSize: Style.iconSizeMedium
        width: buttonSize
        tooltipText: I18n.tr("Comment", "action: highlights the selected text and adds a comment")
        onClicked: {
            EditState.highlightAndComment(root.selection);
            root.done();
        }
    }
}

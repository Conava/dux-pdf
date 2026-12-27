import QtQuick
import qs.Common
import qs.Modules.Edit

EditDock {
    id: root

    bar.objectName: "boxOptions"
    bar.accessibleName: AnnotationKinds.name("textbox")

    Connections {
        target: root.view
        function onEmptyClicked() {
            EditState.finishText();
        }
    }

    BoxOptions {
        look: EditState.typedLook
        changeable: EditState.typing?.before?.can.color ?? false
        deletable: EditState.typing?.before?.can.delete ?? false
        room: root
        onPicked: fields => EditState.restyle(fields)
        onDeleteRequested: EditState.remove(EditState.typing?.before)
    }
}

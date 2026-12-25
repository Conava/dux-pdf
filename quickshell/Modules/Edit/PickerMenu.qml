import QtQuick
import qs.DCommon.Common

AboveMenu {
    id: root

    default property alias choices: holder.children

    width: holder.childrenRect.width + 2 * Style.spacingS + leftPadding + rightPadding

    Item {
        id: holder

        width: parent?.width ?? 0
        height: childrenRect.height + 2 * Style.spacingS
        onChildrenChanged: {
            for (const child of children) {
                child.x = Style.spacingS;
                child.y = Style.spacingS;
            }
        }
    }
}

pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

// The replies below a comment, each with a menu to edit or delete it.
Column {
    id: root

    property var replies: []
    property ReplyDrafts drafts: null
    // the reply that was chosen in the list of annotations
    property string at: ""
    readonly property real bigRadius: Style.cornerRadiusL
    readonly property bool typing: repeater.editorFocused

    signal typed(var reply, string text)
    signal editStarted(var reply)
    signal saved(var reply)
    signal removed(var reply)

    function itemOf(id: string): Item {
        for (let i = 0; i < repeater.count; i++) {
            const item = repeater.itemAt(i) as Item;
            if (item?.objectName === "reply:" + id)
                return item;
        }
        return null;
    }

    function byId(id: string): var {
        return replies.find(reply => reply.id === id) ?? null;
    }

    function date(annot: var): string {
        const time = new Date(annot?.modified ?? NaN);
        return isNaN(time) ? "" : time.toLocaleString(Qt.locale(), Locale.ShortFormat);
    }

    spacing: Style.spacingXXS

    Repeater {
        id: repeater

        property bool editorFocused: false

        // by id, so what is being typed stays when the thread is read again
        model: ScriptModel {
            values: root.replies.map(reply => reply.id)
        }

        StyledRect {
            id: entry

            required property string modelData
            required property int index

            property var reply: root.byId(modelData) ?? ({})
            readonly property var draft: root.drafts?.entries[modelData] ?? null
            readonly property bool editing: draft !== null && draft.edit
            readonly property bool first: index === 0
            readonly property bool last: index === repeater.count - 1
            readonly property bool chosen: root.at === modelData
            readonly property color contentColor: chosen ? Style.onSecondaryContainer : Style.onSurface

            objectName: "reply:" + modelData
            width: root.width
            height: texts.height + 2 * Style.spacingS
            topLeftRadius: first ? root.bigRadius : Style.cornerRadiusXS
            topRightRadius: topLeftRadius
            bottomLeftRadius: last ? root.bigRadius : Style.cornerRadiusXS
            bottomRightRadius: bottomLeftRadius
            color: chosen ? Style.secondaryContainer : Style.isLightMode ? Style.surfaceContainerHighest : Style.surfaceContainerHigh

            Accessible.role: Accessible.ListItem
            Accessible.name: `${reply.author ?? ""}, ${reply.text ?? ""}`

            Column {
                id: texts

                anchors.left: parent.left
                anchors.leftMargin: Style.spacingM
                anchors.right: parent.right
                anchors.rightMargin: Style.spacingS
                anchors.top: parent.top
                anchors.topMargin: Style.spacingS
                spacing: Style.spacingXXS

                Item {
                    width: parent.width
                    height: Style.buttonHeightXS

                    StyledText {
                        anchors.left: parent.left
                        anchors.right: when.left
                        anchors.rightMargin: Style.spacingS
                        anchors.verticalCenter: parent.verticalCenter
                        text: entry.reply.author ?? ""
                        textFormat: Text.PlainText
                        font.pixelSize: Style.fontSizeMedium
                        font.weight: Style.fontWeightMedium
                        color: entry.contentColor
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                    }

                    StyledText {
                        id: when

                        anchors.right: more.visible ? more.left : parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        text: root.date(entry.reply)
                        font.pixelSize: Style.fontSizeSmall
                        color: Style.onSurfaceVariant
                        wrapMode: Text.NoWrap
                    }

                    DActionButton {
                        id: more

                        objectName: "replyMenu"
                        anchors.right: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        visible: !entry.editing && ((entry.reply.can?.comment ?? false) || (entry.reply.can?.delete ?? false))
                        focusPolicy: Qt.TabFocus
                        iconName: "more_vert"
                        tooltipText: I18n.tr("Reply actions", "tooltip")
                        onClicked: {
                            menu.reply = entry.reply;
                            const at = more.mapToItem(menu.parent, 0, more.height);
                            menu.openAt(at.x + more.width - menu.width, at.y);
                        }
                    }
                }

                StyledText {
                    width: parent.width - Style.spacingXS
                    visible: !entry.editing
                    text: entry.reply.text ?? ""
                    textFormat: Text.PlainText
                    font.pixelSize: Style.fontSizeMedium
                    color: entry.contentColor
                    wrapMode: Text.Wrap
                }

                Loader {
                    width: parent.width - Style.spacingXS
                    active: entry.editing
                    visible: active

                    sourceComponent: Column {
                        spacing: Style.spacingXS

                        ReplyField {
                            id: field

                            objectName: "replyEditor"
                            width: parent.width
                            height: Style.textEditHeight
                            cornerRadius: Style.cornerRadiusM
                            Accessible.name: I18n.tr("Edit reply", "name of the field")
                            onTextEdited: {
                                if (text !== entry.draft?.text)
                                    root.typed(entry.reply, text);
                            }
                            onAccepted: root.saved(entry.reply)
                            onFocusStateChanged: focused => repeater.editorFocused = focused
                            Component.onCompleted: {
                                text = entry.draft.text;
                                cursorPosition = text.length;
                                forceActiveFocus();
                            }
                            Component.onDestruction: repeater.editorFocused = false
                        }

                        Row {
                            anchors.right: parent.right
                            spacing: Style.spacingXS

                            DButton {
                                objectName: "cancelReply"
                                focusPolicy: Qt.TabFocus
                                buttonHeight: Style.buttonHeightXS
                                variant: "text"
                                text: I18n.tr("Cancel", "action")
                                onClicked: root.drafts.put(entry.modelData, null)
                            }

                            DButton {
                                objectName: "saveReply"
                                focusPolicy: Qt.TabFocus
                                buttonHeight: Style.buttonHeightXS
                                variant: "tonal"
                                enabled: field.text.trim() !== ""
                                text: I18n.tr("Save", "action")
                                onClicked: root.saved(entry.reply)
                            }
                        }
                    }
                }
            }
        }
    }

    DMenu {
        id: menu

        property var reply: null

        DMenuItem {
            objectName: "editReply"
            visible: menu.reply?.can.comment ?? false
            iconName: "edit"
            text: I18n.tr("Edit", "action")
            onClicked: {
                const reply = menu.reply;
                menu.close();
                root.editStarted(reply);
            }
        }

        DMenuItem {
            objectName: "deleteReply"
            visible: menu.reply?.can.delete ?? false
            iconName: "delete"
            danger: true
            text: I18n.tr("Delete", "action")
            onClicked: {
                const reply = menu.reply;
                menu.close();
                root.removed(reply);
            }
        }
    }
}

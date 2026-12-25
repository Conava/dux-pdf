import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets

Item {
    id: root

    // tells SettingsGroup to give it the full width
    readonly property bool isSettingsRow: true
    readonly property string title: I18n.tr("Author", "document property")
    readonly property string subtitle: I18n.tr("Stored in new comments and documents.", "description of the author name")
    readonly property string keywords: I18n.tr("name", "settings search keywords, space separated")
    property bool highlighted: false
    property alias text: field.text
    // the name the field was last filled with
    property string shown: ""

    // Only what was typed here: another window may have changed the name since.
    function store(): void {
        field.commitInputMethod();
        if (field.text !== shown)
            OwnSettings.set("author", field.text);
        // without the spaces around it
        fill();
    }

    function fill(): void {
        shown = OwnSettings.author;
        field.text = shown;
    }

    width: parent?.width ?? 0
    implicitHeight: column.height + Style.spacingM * 2
    height: implicitHeight
    Component.onCompleted: fill()

    Connections {
        target: OwnSettings
        function onAuthorChanged() {
            if (field.text === root.shown && field.preeditText === "")
                root.fill();
        }
    }

    TapHandler {
        onTapped: field.forceActiveFocus()
    }

    HoverHandler {
        cursorShape: Qt.IBeamCursor
    }

    Rectangle {
        anchors.fill: parent
        visible: root.highlighted || field.inputFocused
        radius: Style.groupedListOuterRadius
        color: root.highlighted ? SettingsMetrics.rowHighlightColor : "transparent"
        border.width: field.inputFocused ? Math.max(Style.focusRingWidth, Style.outlineWidthFocused) : 0
        border.color: Style.focusRingColor
    }

    Column {
        id: column

        x: SettingsMetrics.rowPaddingH
        y: Style.spacingM
        width: root.width - x * 2
        spacing: Style.spacingXXS

        StyledText {
            width: parent.width
            text: root.title
            font.pixelSize: Style.fontSizeSmall
            color: Style.onSurfaceVariant
            Accessible.ignored: true
        }

        DTextField {
            id: field

            x: -contentPadding
            width: parent.width + contentPadding * 2
            height: Math.round(Style.fontSizeLarge * 1.5)
            topPadding: 0
            bottomPadding: 0
            backgroundColor: "transparent"
            borderWidth: 0
            focusedBorderWidth: 0
            font.pixelSize: Style.fontSizeLarge
            placeholderText: I18n.tr("No name", "placeholder of the author name")
            hidePlaceholderOnFocus: false
            maximumLength: 200
            Accessible.name: root.title
            Accessible.description: root.subtitle
            onAccepted: root.store()
            onInputFocusedChanged: {
                if (!inputFocused)
                    root.store();
            }
        }

        StyledText {
            width: parent.width
            topPadding: Style.spacingXXS
            text: root.subtitle
            font.pixelSize: Style.fontSizeSmall
            color: Style.onSurfaceVariant
            wrapMode: Text.Wrap
            Accessible.ignored: true
        }
    }
}

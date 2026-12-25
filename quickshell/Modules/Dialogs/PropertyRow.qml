import QtQuick
import qs.DCommon.Common
import qs.DCommon.Settings
import qs.DCommon.Widgets

Item {
    id: root

    // tells SettingsGroup to give it the full width
    readonly property bool isSettingsRow: true

    property string label: ""
    property string value: ""
    property bool editable: false
    property string placeholder: ""
    property real labelWidth: caption.implicitWidth
    property bool first: false
    property bool last: false
    property alias text: field.text

    function forceActiveFocus(): void {
        field.forceActiveFocus();
    }

    function selectAll(): void {
        field.selectAll();
    }

    function commitInputMethod(): void {
        field.commitInputMethod();
    }

    width: parent?.width ?? 0
    implicitHeight: Math.max(Style.minimumTouchTargetSize, editable ? 0 : valueText.implicitHeight + Style.spacingM * 2)
    height: implicitHeight

    Accessible.role: Accessible.StaticText
    Accessible.name: label
    Accessible.description: value
    Accessible.ignored: editable

    TapHandler {
        enabled: root.editable
        onTapped: field.forceActiveFocus()
    }

    StyledText {
        id: caption

        anchors.left: parent.left
        anchors.leftMargin: SettingsMetrics.rowPaddingH
        anchors.verticalCenter: parent.verticalCenter
        // in a narrow window a long label gives way to the value
        width: Math.min(root.labelWidth, (root.width - SettingsMetrics.rowPaddingH * 2) * 0.45)
        text: root.label
        font.pixelSize: Style.fontSizeMedium
        color: Style.onSurfaceVariant
        elide: Text.ElideRight
        wrapMode: Text.NoWrap
    }

    StyledText {
        id: valueText

        anchors.left: caption.right
        anchors.leftMargin: Style.spacingL
        anchors.right: parent.right
        anchors.rightMargin: SettingsMetrics.rowPaddingH
        anchors.verticalCenter: parent.verticalCenter
        visible: !root.editable
        text: root.value
        font.pixelSize: Style.fontSizeMedium
        color: Style.onSurface
        wrapMode: Text.Wrap
    }

    DTextField {
        id: field

        anchors.left: caption.right
        anchors.leftMargin: Style.spacingL - contentPadding
        anchors.right: parent.right
        anchors.top: parent.top
        height: parent.height
        visible: root.editable
        enabled: root.enabled
        backgroundColor: "transparent"
        borderWidth: 0
        focusedBorderWidth: 0
        placeholderText: root.placeholder
        hidePlaceholderOnFocus: false
        Accessible.name: root.label
    }

    Rectangle {
        anchors.fill: parent
        visible: field.inputFocused
        color: "transparent"
        border.width: Math.max(Style.focusRingWidth, Style.outlineWidthFocused)
        border.color: Style.focusRingColor
        topLeftRadius: root.first ? Style.groupedListOuterRadius : Style.groupedListInnerRadius
        topRightRadius: topLeftRadius
        bottomLeftRadius: root.last ? Style.groupedListOuterRadius : Style.groupedListInnerRadius
        bottomRightRadius: bottomLeftRadius
    }
}

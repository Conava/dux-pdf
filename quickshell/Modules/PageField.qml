import QtQuick
import qs.Common
import qs.DCommon.Common
import qs.DCommon.Widgets

FocusScope {
    id: root

    property int count: 0
    property int current: 0
    property bool compact: false
    property real maximumWidth: Infinity

    signal picked(int index)
    signal finished

    function selectAll(): void {
        input.selectAll();
    }

    function reset(): void {
        input.text = Qt.binding(() => String(root.current + 1));
    }

    readonly property real inset: compact ? Style.spacingS : Style.spacingL
    readonly property real widestInput: Math.ceil(widest.advanceWidth) + Style.spacingXS
    readonly property real fullWidth: widestInput + row.spacing + total.implicitWidth + inset * 2
    readonly property bool roomy: fullWidth <= maximumWidth

    // room for the longest number, so the toolbar stays still while pages go by
    implicitWidth: roomy ? fullWidth : widestInput + inset * 2
    implicitHeight: Style.buttonHeightS

    Rectangle {
        anchors.fill: parent
        radius: Style.fullRadius(width, height)
        color: Style.surfaceContainerHighest

        FocusRing {
            visible: input.activeFocus
        }

        TapHandler {
            onTapped: input.forceActiveFocus()
        }

        HoverHandler {
            cursorShape: Qt.IBeamCursor
        }
    }

    StyledTextMetrics {
        id: widest

        font: total.font
        text: "0".repeat(Math.max(2, String(root.count).length))
    }

    Row {
        id: row

        // numbers read left to right in every language
        LayoutMirroring.enabled: false
        LayoutMirroring.childrenInherit: true
        anchors.centerIn: parent
        spacing: Style.spacingXS

        TextInput {
            id: input

            // one more for the cursor
            width: Math.ceil(contentWidth) + 1
            focus: true
            activeFocusOnTab: true
            text: String(root.current + 1)
            font: total.font
            color: Style.onSurface
            selectionColor: Style.primary
            selectedTextColor: Style.onPrimary
            selectByMouse: true
            clip: true
            maximumLength: String(root.count).length
            inputMethodHints: Qt.ImhDigitsOnly
            validator: RegularExpressionValidator {
                regularExpression: /[0-9]*/
            }
            Accessible.role: Accessible.EditableText
            Accessible.name: I18n.tr("Page number", "accessible name of the field with the current page")

            onAccepted: {
                const page = parseInt(text, 10);
                root.reset();
                if (page > 0)
                    root.picked(Math.min(page, root.count) - 1);
                root.finished();
            }
            onActiveFocusChanged: {
                // after the click that brought the focus has set the cursor
                if (activeFocus)
                    Qt.callLater(input.selectAll);
                else
                    root.reset();
            }
            Keys.onEscapePressed: {
                root.reset();
                root.finished();
            }
            Keys.onShortcutOverride: event => event.accepted = event.key === Qt.Key_Escape
        }

        StyledText {
            id: total

            visible: root.roomy
            text: "/ " + root.count
            font.pixelSize: Style.fontSizeMedium
            font.features: ({
                    "tnum": 1
                })
            color: Style.onSurfaceVariant
        }
    }
}

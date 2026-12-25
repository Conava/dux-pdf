import QtQuick
import qs.DCommon.Common
import qs.Modules.View
import qs.Services

Item {
    id: root

    required property string docId
    required property string page
    required property int rev
    required property real pageWidth
    required property real pageHeight
    required property real maximumWidth
    required property real maximumHeight
    required property int fit
    // turn(before, after): degrees from one look of the page to another
    required property var turn
    property var elevation: Style.elevationLevel1

    // document content, the same in both themes
    readonly property color paper: "#ffffff"
    readonly property real pageScale: Math.min(maximumWidth / Math.max(1, pageWidth), maximumHeight / Math.max(1, pageHeight))

    width: Math.max(1, Math.round(pageWidth * pageScale))
    height: Math.max(1, Math.round(pageHeight * pageScale))

    ElevationShadow {
        anchors.fill: parent
        level: root.elevation
        targetColor: root.paper
        targetRadius: 0
    }

    PageImage {
        property int comingRev: 0
        property int shownRev: 0
        readonly property real turned: shownRev > 0 ? root.turn(shownRev, root.rev) : 0
        readonly property bool sideways: turned % 180 !== 0

        anchors.centerIn: parent
        width: sideways ? parent.height : parent.width
        height: sideways ? parent.width : parent.height
        rotation: turned
        fillMode: Image.PreserveAspectFit
        antialiasing: true
        key: Tiles.fitKey(root.docId, root.page, root.rev, root.fit)
        onSourceChanged: comingRev = picture?.rev ?? root.rev
        onStatusChanged: {
            if (status === Image.Ready)
                shownRev = comingRev;
        }
    }
}

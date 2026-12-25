pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell

// Also serves as DC.I18n.backend. There are no catalogs yet, so every term reads as written.
Singleton {
    readonly property bool isRtl: Qt.locale().textDirection === Qt.RightToLeft

    function tr(term, context) {
        return term;
    }
}

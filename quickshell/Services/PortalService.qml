pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Services

Singleton {
    id: root

    property string scheme: "none"
    // No preference, or no portal, stays dark like the rest of the Dux desktop.
    readonly property bool prefersLight: scheme === "light"

    Component.onCompleted: Backend.subscribe("colorScheme", data => root.scheme = data.scheme || "none")
}

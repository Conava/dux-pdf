import Quickshell
import qs.Services

ShellRoot {
    // singletons are made when something needs them
    readonly property bool connected: Backend.connected
}

//@ pragma Env QT_WAYLAND_DISABLE_WINDOWDECORATION=1
//@ pragma Env QSG_RENDER_LOOP=threaded
//@ pragma Env QT_QUICK_CONTROLS_STYLE=Material
//@ pragma UseQApplication
//@ pragma AppId io.github.conava.DuxPdf
//@ pragma RenderControl
//@ pragma DiskCache

pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Wayland
import qs.Common
import qs.DCommon.Common as DC
import qs.Modules
import qs.Services

ShellRoot {
    id: root

    readonly property string appId: "io.github.conava.DuxPdf"

    function showWindow() {
        if (!windowLoader.active) {
            windowLoader.active = true;
            return;
        }
        const window = windowLoader.item as MainWindow;
        if (window && !window.visible) {
            window.comeBack();
            return;
        }
        raising.tries = 0;
        raising.restart();
    }

    Component.onCompleted: {
        Quickshell.watchFiles = Quickshell.env("DPDF_DISABLE_HOT_RELOAD") !== "1";
        DC.Log.backend = Log;
        DC.I18n.backend = I18n;
        DC.Paths.backend = AppPaths;
        DC.Style.settings = SettingsData;
        DC.Style.theme = Theme;
        DC.Host.session = SessionService;
        DC.Host.cache = CacheData;
    }

    Connections {
        target: Backend
        function onShowRequested() {
            root.showWindow();
        }
        function onOpenRequested(paths, newDocument) {
            const window = windowLoader.item as MainWindow;
            if (window?.quitting)
                window.comeBack();
            Documents.open(paths);
            if (newDocument)
                Documents.create();
        }
        function onQuitRequested() {
            // the window asks, but one that was started hidden isn't there yet
            if (!windowLoader.item)
                Documents.quit([]);
        }
        function onQuitRefused(documents) {
            Documents.takeBack(documents);
            if (windowLoader.item)
                return;
            root.showWindow();
            Backend.call("ui.stay", null, null);
        }
    }

    // Left alone, Qt takes the window off the screen when the compositor asks to close it, and one that is shown
    // again for a question gets a new place and size. With nothing to ask yet, it still goes right away.
    Connections {
        target: (windowLoader.item as MainWindow)?.contentItem.Window.window ?? null

        function onClosing(close) {
            close.accepted = false;
            Qt.callLater(() => {
                const window = windowLoader.item as MainWindow;
                if (!window)
                    return;
                window.requestClose();
                if (!window.asking)
                    window.visible = false;
            });
        }
    }

    // Every window of the app is a process of its own with the same app id, and nothing but the title tells their
    // toplevels apart. Looked up on demand: a binding would wake the app for every window change on the desktop.
    Timer {
        id: raising

        property int tries: 0

        interval: 20
        repeat: true
        triggeredOnStart: true
        onTriggered: {
            const window = windowLoader.item as MainWindow;
            tries++;
            const all = ToplevelManager.toplevels.values.filter(toplevel => toplevel.appId === root.appId);
            const named = all.filter(toplevel => toplevel.title === window?.title);
            // a compositor may show another title than the one it was given
            const own = named.length === 1 ? named[0] : tries >= 50 && all.length === 1 ? all[0] : null;
            if (own) {
                if (own.minimized)
                    own.minimized = false;
                own.activate();
            } else if (window && tries < 50) {
                // an invisible character
                if (named.length > 1)
                    window.titleMark = "\u2063";
                return;
            }
            stop();
            if (window)
                window.titleMark = "";
        }
    }

    LazyLoader {
        id: windowLoader
        active: Quickshell.env("DPDF_START_HIDDEN") !== "1"

        MainWindow {}
    }
}

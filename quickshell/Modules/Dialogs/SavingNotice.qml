import QtQuick
import qs.DCommon.Common
import qs.Services

Timer {
    id: root

    property bool active: false
    property bool shown: false
    property string text: I18n.tr("Saving…", "toast while a file is written")
    // longer than the backend works on one file
    readonly property int longest: 300000

    interval: Timing.settle
    onActiveChanged: {
        if (active) {
            restart();
            return;
        }
        stop();
        if (shown && ToastService.message === text)
            ToastService.dismiss();
        shown = false;
    }
    onTriggered: {
        // how far the work is says more
        if (ToastService.active && ToastService.progress >= 0)
            return;
        shown = true;
        ToastService.show(text, {
            "duration": longest
        });
    }
}

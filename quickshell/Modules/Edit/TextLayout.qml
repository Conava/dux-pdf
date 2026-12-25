import QtQuick
import qs.Services

QtObject {
    id: root

    property string text: ""
    property real fontSize: 0
    property real width: 0

    property bool wanted: true

    property bool ready: false
    property real height: 0
    property string family: ""
    property string missing: ""

    property bool busy: false
    property bool due: false
    property int lastSeq: 0
    property var asked: null
    readonly property bool settled: asked?.text === text && asked?.fontSize === fontSize && asked?.width === width
    // an answer can come after the text box was closed
    readonly property var life: ({
            "over": false
        })

    // also for a request that failed
    signal answered

    function ask(): void {
        due = wanted && fontSize > 0 && width > 0;
        if (busy || !due)
            return;
        due = false;
        busy = true;
        const life = root.life;
        const what = {
            "text": text,
            "fontSize": fontSize,
            "width": width
        };
        Backend.call("textbox.layout", Object.assign({
            "seq": ++lastSeq
        }, what), answer => {
            if (life.over)
                return;
            busy = false;
            if (answer.ok) {
                height = answer.height;
                family = answer.family;
                missing = answer.missing ?? "";
                ready = true;
            }
            asked = what;
            answered();
            if (due)
                ask();
        });
    }

    Component.onDestruction: life.over = true
    onWantedChanged: Qt.callLater(ask)
    onTextChanged: Qt.callLater(ask)
    onFontSizeChanged: Qt.callLater(ask)
    onWidthChanged: Qt.callLater(ask)
}

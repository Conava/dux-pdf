import QtQuick
import qs.Services

Image {
    id: root

    required property string key
    property var picture: null
    property string attachedKey: ""

    readonly property bool failed: picture?.error !== undefined
    readonly property bool settled: failed || status === Image.Ready

    function attach() {
        if (attachedKey)
            Tiles.detach(attachedKey, root);
        attachedKey = key;
        if (key)
            Tiles.attach(key, root);
    }

    asynchronous: true
    cache: false
    retainWhileLoading: true
    visible: status === Image.Ready || source.toString() !== ""

    onKeyChanged: attach()
    onPictureChanged: {
        if (picture?.path)
            source = "file://" + picture.path;
    }
    Component.onDestruction: {
        if (attachedKey)
            Tiles.detach(attachedKey, root);
    }
}

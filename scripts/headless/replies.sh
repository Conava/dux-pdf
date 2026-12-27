# Comment replies: the thread in the card and the list, answering while reading, edit and delete, and what is typed
# through closing the card, a save and a crash.
# headless-timeout: 240

cat >"$W/tree/RepliesProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Common
import qs.Services

QtObject {
    id: root

    property var window: null
    readonly property Item content: window?.contentItem?.Window.window?.contentItem ?? null

    function find(item, wanted) {
        if (!item?.visible || wanted(item))
            return item?.visible ? item : null;
        for (const child of item.children) {
            const found = find(child, wanted);
            if (found)
                return found;
        }
        return null;
    }
    function named(name) {
        return find(content, item => item.objectName === name && item.width > 0);
    }

    property IpcHandler handler: IpcHandler {
        target: "replies"

        function middle(name: string): string {
            const item = root.named(name);
            if (!item?.enabled)
                return "";
            const at = item.mapToItem(null, item.width / 2, item.height / 2);
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function text(name: string): string {
            return root.named(name)?.text ?? "";
        }
        function open(): string {
            return root.named("commentCard") ? "1" : "0";
        }
        // the card stays inside of the window
        function inside(): string {
            const card = root.named("commentCard");
            const at = card?.mapToItem(null, 0, 0);
            return at && at.x >= 0 && at.y >= 0 && at.x + card.width <= root.content.width && at.y + card.height <= root.content.height ? "1" : "0";
        }
        function at(x: real, y: real): string {
            const view = root.named("pageView");
            const at = view.mapToItem(null, view.mapFromPage(view.pages[0][0], Qt.point(x, y)));
            return Math.round(at.x) + " " + Math.round(at.y);
        }
        function list(): void {
            SessionData.sidebarView = "annots";
        }
        function run(id: string): void {
            root.window.run(id);
        }
    }
}
Q
stop "$APP"
trap 'shot end 2>/dev/null; cleanup' EXIT
sed -i '$d' "$W/tree/shell.qml"
printf '\n    RepliesProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

probe() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call replies "$@" 2>/dev/null; }
says() { [ "$(probe "${@:2}")" = "$1" ]; }
expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
to() { pointer m $(($1 + 1)) "$2"; pointer m "$1" "$2"; sleep 0.12; }
click() {
    wait_until "$1 to show" 6 eval '[ -n "$(probe middle '"'$1'"')" ]'
    sleep 0.35
    to $(probe middle "$1")
    pointer c
    sleep 0.3
}
tap() { to $(probe at "$1" "$2"); pointer c; sleep 0.3; }
ctrl() { wtype -M ctrl -k "$1" -m ctrl; sleep 0.3; }
look() { backend look "$file" >"$W/$1.json"; }
# the reply with that text and the text of what it answers, per page
thread() {
    python3 -I -c 'import json, sys
pages = json.load(open(sys.argv[1]))["annots"]
for page in pages:
    texts = {a["id"]: a["text"] for a in page}
    for a in page:
        if a.get("parent"): print(a["text"] + " -> " + texts.get(a["parent"], "?"))' "$W/$1.json"
}
has() { look now && thread now | grep -qxF "$1"; }
lacks() { look now && ! thread now | grep -qF "$1"; }
kept=$W/state/dpdf/recovery
drafted() { [ -n "$(find "$kept" -name draft)" ]; }
unfinished() { wait_until "what isn't finished to be on disk" 8 drafted; sleep 3.3; }
hash() { sha256sum "$1" | cut -d' ' -f1; }
sharp() { wait_until "a sharp page" 10 app_shows "$1"; }
app_shows() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$(app_windows | tail -1)" call headless shows 2>/dev/null)" = "$1" ]; }

mkdir -p "$W/home/Documents" "$W/config/dms" "$W/state/dms"
echo '{}' >"$W/config/dms/settings.json"
echo '{"isLightMode": true}' >"$W/state/dms/session.json"
file=$W/home/Documents/review.pdf
cp "$W/pdfs/review.pdf" "$file"
original=$(hash "$file")
root="The log says 02:10. Which one is right?"

launch_app "$file"
sharp "$file"
pointer m 5 5
sleep 0.3

# reading: the thread, and an answer
tap 140 137
wait_until "the card" 6 says 1 open
sleep 0.8
shot card
expect "the card stays inside of the window" says 1 inside
click replyField
wtype "I will attach the log to the letter."
sleep 0.3
shot typing
wtype -M ctrl -k Return -m ctrl
wait_until "the reply" 8 has "I will attach the log to the letter. -> $root"
wait_until "the field to be empty" 6 says "" text replyField
sleep 0.5
shot answered
expect "browse mode stays" eval 'look now && grep -q "\"mode\": \"browse\"" "$W/now.json"'
expect "the file is untouched until it is saved" [ "$(hash "$file")" = "$original" ]

# a reply of one's own is edited and deleted from its menu
click replyMenu
shot menu
click editReply
wait_until "the field of the reply" 6 eval '[ -n "$(probe middle replyEditor)" ]'
sleep 0.3
shot editing
wtype " Checked."
click saveReply
wait_until "the edited reply" 8 has "02:10 is the first warning. It stopped at 02:40. Checked. -> $root"
click replyMenu
click deleteReply
wait_until "the reply to be gone" 8 lacks "02:10 is the first warning"
shot deleted
ctrl z
wait_until "it to be back" 8 has "02:10 is the first warning. It stopped at 02:40. Checked. -> $root"

# an edit in the thread is stored when the card closes, like the comment
click replyMenu
click editReply
wait_until "the field of the reply" 6 eval '[ -n "$(probe middle replyEditor)" ]'
wtype " Twice."
tap 500 200
wait_until "the edit of the closed card" 8 has "02:10 is the first warning. It stopped at 02:40. Checked. Twice. -> $root"
tap 140 137
wait_until "the card" 6 says 1 open

# what is typed stays when the card closes, and Save takes it along
click replyField
wtype "Not sent yet"
tap 500 200
wait_until "the card to close" 6 says 0 open
expect "nothing was sent" lacks "Not sent yet"
tap 140 137
wait_until "the card" 6 says 1 open
wait_until "what was typed" 6 says "Not sent yet" text replyField
ctrl s
wait_until "the saved file" 10 eval 'look now && grep -q "\"dirty\": false" "$W/now.json"'
expect "with the reply" has "Not sent yet -> $root"
tap 500 200

probe list
sleep 1
shot list
click replyRow
wait_until "the card of the chosen reply" 6 says 1 open
sleep 0.6
shot chosen
tap 500 200

# opened again the file has the thread
probe run close
sleep 0.5
launch_app "$file"
sharp "$file"
expect "the saved thread" has "Not sent yet -> $root"
expect "and the typed one" has "I will attach the log to the letter. -> $root"

# closing asks about a reply that only waits in its field
tap 140 137
wait_until "the card" 6 says 1 open
click replyField
wtype "Only typed"
tap 500 200
probe run close
wait_until "the question about closing" 8 eval '[ -n "$(probe middle save-give-up)" ]'
fact "ok   closing asks about a typed reply"
click save-give-up
sleep 0.5
launch_app "$file"
sharp "$file"
expect "given up it isn't in the file" lacks "Only typed"

# a reply that is being typed comes back after a crash
tap 140 137
wait_until "the card" 6 says 1 open
click replyField
wtype "Half an answer"
unfinished
crash_app
launch_app
sharp "$file"
wait_until "the reply that was being typed" 10 has "Half an answer -> $root"
fact "ok   the typed reply is back after a crash"

# deleting the comment takes the thread, undo brings all back
ctrl e
sleep 0.8
tap 140 137
wait_until "the card" 6 says 1 open
sleep 0.5
shot edit-card
look before
click deleteAnnotation
wait_until "the thread to be gone" 8 lacks "$root"
expect "the other note keeps its reply" has "Requested. They answer in January. -> Ask the supplier for the service record before we send this."
ctrl z
wait_until "all of it to be back" 8 has "Half an answer -> $root"
look after
expect "as before" [ "$(thread before)" = "$(thread after)" ]

# a thread longer than the window scrolls inside of the card, and a sent reply comes into view
tap 140 137
wait_until "the card" 6 says 1 open
for n in 1 2 3 4 5 6; do
    click replyField
    wtype "Follow-up $n, long enough that it takes two lines in the card of this comment."
    wtype -M ctrl -k Return -m ctrl
    wait_until "follow-up $n" 8 has "Follow-up $n, long enough that it takes two lines in the card of this comment. -> $root"
done
sleep 0.8
shot long
expect "the long card stays inside of the window" says 1 inside
click replyField
wtype "One line"
wtype -k Return
wtype "a second"
wtype -k Return
wtype "a third"
sleep 0.3
shot lines
expect "and with a reply of several lines" says 1 inside
note_app
dpdf kill --force >>"$W/out/launch.log" 2>&1
wait_until "the app to end" 10 all_gone $APP $UI
APP='' UI=''
finish

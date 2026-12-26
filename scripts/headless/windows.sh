# Several windows, each a process of its own, and the dialogs that are only forms, down to the narrowest window.
# headless-timeout: 300
# headless-scale: 1.5

cat >"$W/tree/WindowsProbe.qml" <<'Q'
import QtQuick
import Quickshell.Io
import qs.Services

QtObject {
    id: root

    property var window: null

    function find(item, name) {
        if (!item || item.objectName === name)
            return item;
        for (const child of item.children) {
            const found = find(child, name);
            if (found)
                return found;
        }
        return null;
    }
    function named(name) {
        return find(root.window?.contentItem?.Window.window?.contentItem ?? null, name);
    }

    property IpcHandler handler: IpcHandler {
        target: "windows"

        function paths(): string {
            return Documents.tabs.map(tab => tab.path).join(" ");
        }
        function current(): string {
            return Documents.current?.path ?? "";
        }
        function toast(): string {
            return ToastService.active ? ToastService.message : "";
        }
        function title(): string {
            return root.window.title;
        }
        function open(path: string): void {
            Documents.openHere([path]);
        }
        function run(id: string): void {
            root.window.run(id);
        }
        function closeWindow(): void {
            root.window.requestClose();
        }
        function closeBusy(): void {
            const end = Date.now() + 600;
            while (Date.now() < end) {}
            root.window.requestClose();
        }
        function choice(): string {
            return root.named("settings-openIn").value;
        }
        function rotate(): void {
            const document = Documents.current;
            document.edit({
                "type": "pages.rotate",
                "pages": [document.pages[0][0]],
                "by": 90
            }, null);
        }
        function edited(): string {
            return Documents.current?.dirty ? "1" : "0";
        }
        // a point of the item at these shares of its width and height, in the window
        function spot(name: string, x: real, y: real): string {
            const item = root.named(name);
            const at = item?.mapToItem(null, item.width * x, item.height * y);
            return at ? Math.round(at.x) + " " + Math.round(at.y) : "";
        }
    }
}
Q
sed -i '$d' "$W/tree/shell.qml"
printf '\n    WindowsProbe {\n        window: windowLoader.item\n    }\n}\n' >>"$W/tree/shell.qml"

expect() {
    local what=$1
    shift
    if "$@"; then fact "ok   $what"; else fail "$what"; fi
}
soon() {
    local what=$1 end=$((SECONDS + 9))
    shift
    until "$@"; do
        [ "$SECONDS" -lt "$end" ] || { fail "$what"; return; }
        sleep 0.05
    done
    fact "ok   $what"
}
# the UI processes of the windows, oldest first; only this run's own runtime folder is looked at
backend_of() { grep -lx "$1" "$XDG_RUNTIME_DIR"/dpdf-*.pid | sed 's/.*dpdf-\([0-9]*\)\.pid/\1/'; }
note_apps() { APP=$(for ui in $(pids); do backend_of "$ui"; done | tr '\n' ' '); }
pids() { for f in $(ls -tr "$XDG_RUNTIME_DIR"/dpdf-*.pid 2>/dev/null); do cat "$f"; echo; done | grep .; }
in_window() { DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "$1" call windows "${@:2}" 2>/dev/null; }
has() { [ "$(in_window "$1" paths)" = "$2" ]; }
count() { [ "$(hyprctl clients | grep -c 'mapped: 1')" = "$1" ] && [ "$(pids | wc -l)" = "$1" ]; }
front() { [ "$(hyprctl activewindow | awk '/^\tpid:/ { print $2 }')" = "$1" ]; }
front_shows() { front "$1" && [ "$(in_window "$1" current)" = "$2" ]; }
owner() {
    local ui
    for ui in $(pids); do [[ " $(in_window "$ui" paths) " == *" $1 "* ]] && echo "$ui"; done
}
owned() { [ "$(owner "$1" | wc -l)" = "${2:-1}" ]; }
owned_by() { [ "$(owner "$2")" = "$1" ]; }
focus() {
    hyprctl dispatch "hl.dsp.focus({window=\"pid:$1\"})" >/dev/null
    soon "a window gets the keyboard" front "$1"
    # the backend learns of it a moment later
    sleep 0.3
}
drawn() { [ "$(DPDF_LOG_LEVEL=warn dpdf qs ipc --pid "${1:-$(pids)}" call headless shows 2>/dev/null)" = "${2:-$text}" ]; }
nothing() { [ -z "$(ls -d "$XDG_RUNTIME_DIR"/dpdf-* 2>/dev/null)" ]; }
launch() { dpdf "$@" >>"$W/out/launch.log" 2>&1; }
at_once() {
    local file starting=()
    for file in "$@"; do launch "$file" & starting+=($!); done
    wait "${starting[@]}"
}
toasted() { [ "$(in_window "$1" toast)" = "$2" ]; }
all_seen() { [ "$(hyprctl clients | grep -c 'mapped: 1')" = "$(pids | wc -l)" ] && [ "$(pids | wc -l)" = "$(ls "$XDG_RUNTIME_DIR"/dpdf-*.sock 2>/dev/null | wc -l)" ]; }
gone() {
    local p
    for p in "$@"; do kill -0 "$p" 2>/dev/null && return 1; done
    return 0
}
press() { hyprctl dispatch "hl.dsp.send_shortcut({mods=\"${2:-}\", key=\"$1\"})" >/dev/null; sleep 0.15; }
theme() {
    mkdir -p "$W/config/dms" "$W/state/dms"
    echo '{}' >"$W/config/dms/settings.json"
    echo "{\"isLightMode\": $1}" >"$W/state/dms/session.json"
}
setting() { grep -q "\"openIn\": \"$1\"" "$W/config/dpdf/config.json" 2>/dev/null; }
click() {
    local x y
    read -r x y <<<"$(in_window "$1" spot "$2" "$3" "$4")"
    pointer m $(hyprctl clients | awk -v pid="$1" -v x="$x" -v y="$y" '/^\tat:/ { split($2, at, ",") } /^\tpid:/ && $2 == pid { print at[1] + x, at[2] + y }')
    sleep 0.1
    pointer c
}
narrow() {
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=420,y=700})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    sleep 0.6
}

theme true
stop "$APP"
# further windows need the probe too, which only this copy of the UI has
export DPDF_SHELL_DIR=$W/tree
text=$W/pdfs/text.pdf links=$W/pdfs/links.pdf

# before anything uses the pointer or a key: a window without any input yet has to come forward too
mkdir -p "$W/config/dpdf"
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
launch "$text"
soon "a first window" count 1
untouched=$(pids)
soon "with its file" drawn
launch "$links"
soon "and a second" count 2
note_apps
sleep 1
launch "$text"
soon "a window without any input yet comes to the front" front_shows "$untouched" "$text"
expect "and none is started" count 2
sleep 0.5
shot untouched
rebuilt=$W/pdfs/rebuilt.pdf
cp "$links" "$rebuilt"
launch "$rebuilt"
soon "a third window" owned "$rebuilt"
note_apps
soon "shows its file" drawn "$(owner "$rebuilt")" "$rebuilt"
cp "$text" "$W/pdfs/rebuilt.new"
mv "$W/pdfs/rebuilt.new" "$rebuilt"
launch "$rebuilt"
soon "a file that was rebuilt since opens anew" owned "$rebuilt" 2
soon "in a window of its own" count 4
note_apps
dpdf kill >>"$W/out/launch.log" 2>&1
echo '{}' >"$W/config/dpdf/config.json"

start_app
first=$UI
mkdir -p "$W/one" "$W/two"
cp "$links" "$W/one/same.pdf"
cp "$text" "$W/two/same.pdf"

launch "$text"
soon "a file opens in the running window" has "$first" "$text"
in_window "$first" run settings
sleep 0.6
shot settings-light
theme false
sleep 0.6
shot settings-dark
click "$first" settings-openIn 0.92 0.5
soon "a choice counts at once" setting window
sleep 0.4
shot settings-window
chosen() { [ "$(in_window "$first" choice)" = "$1" ]; }
echo '{' >"$W/config/dpdf/config.json"
click "$first" settings-openIn 0.8 0.5
soon "a choice that can't be stored is said" toasted "$first" "Couldn't save the settings"
soon "and taken back" chosen window
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
theme true
narrow
shot settings-narrow
theme false
sleep 0.6
shot settings-narrow-dark
theme true
press Escape
in_window "$first" run properties
sleep 0.6
shot properties-narrow
press Escape
hyprctl dispatch 'hl.dsp.window.float({action="unset"})' >/dev/null
sleep 0.4
in_window "$first" run properties
sleep 0.6
shot properties-light
theme false
sleep 0.6
shot properties-dark
press Escape
sleep 0.4
in_window "$first" run edit
sleep 0.4
in_window "$first" run properties
sleep 0.6
shot properties-edit-dark
theme true
sleep 0.6
shot properties-edit
press Escape
in_window "$first" run edit

at_once "$links" "$W/one/same.pdf" "$W/two/same.pdf"
soon "three files at the same moment get a window each" count 4
note_apps
for file in "$text" "$links" "$W/one/same.pdf" "$W/two/same.pdf"; do
    soon "${file#"$W"/} is open in one window" owned "$file"
done
sleep 0.5
shot windows
one=$(owner "$W/one/same.pdf") two=$(owner "$W/two/same.pdf") third=$(owner "$links")
expect "the two have the same title" [ "$(in_window "$one" title)" = "$(in_window "$two" title)" ]

revealed() {
    soon "$1" front_shows "$first" "$text"
    expect "and opens nowhere else" owned "$text"
    focus "$one"
}
ln -s "$text" "$W/pdfs/link.pdf"
focus "$one"
launch "$text"
revealed "a file that is open comes to the front, with a window for each"
launch "$W/pdfs/link.pdf"
revealed "also through a link"
echo '{"openIn": "tab"}' >"$W/config/dpdf/config.json"
launch "$text"
revealed "and with tabs"
in_window "$one" open "$text"
revealed "and from inside another window"
in_window "$one" open "$text"
soon "which says so" toasted "$one" "Already open in another window"
soon "and stays as it was" has "$one" "$W/one/same.pdf"
focus "$one"
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
expect "no window came of it" count 4

opens_too() { DPDF_SOCKET=$XDG_RUNTIME_DIR/dpdf-$(backend_of "$1").sock dpdf ipc ui.open "paths=$2" >/dev/null; }
opens_too "$one" "$text"
soon "a file can still end up in two windows" owned "$text" 2
in_window "$one" run edit
in_window "$first" run edit
sleep 0.4
in_window "$one" rotate
in_window "$first" rotate
changed() { [ "$(in_window "$1" edited)" = "$2" ]; }
soon "both change it" changed "$one" 1
soon "each on its own" changed "$first" 1
in_window "$one" run save
soon "one saves it" changed "$one" 0
saved=$(md5sum "$text")
in_window "$first" run save
sleep 1
shot changed
expect "the other doesn't overwrite that" [ "$(md5sum "$text")" = "$saved" ]
click "$first" save-give-up 0.5 0.5
soon "without a yes" changed "$first" 0
expect "after which it does" [ "$(md5sum "$text")" != "$saved" ]

stuck=$(backend_of "$third")
focus "$third"
echo '{"openIn": "tab"}' >"$W/config/dpdf/config.json"
cp "$links" "$W/pdfs/new.pdf"
kill -STOP "$stuck"
started=$(date +%s%3N)
launch "$W/pdfs/new.pdf"
check "a window that hangs holds the next file up, in ms" $(($(date +%s%3N) - started)) 3500
soon "which another window takes" owned "$W/pdfs/new.pdf"
holder=$(owner "$W/pdfs/new.pdf")
focus "$two"
[ "$holder" != "$two" ] || focus "$one"
started=$(date +%s%3N)
launch "$W/pdfs/new.pdf"
check "nor one that is open, in ms" $(($(date +%s%3N) - started)) 3500
soon "which comes to the front" front_shows "$holder" "$W/pdfs/new.pdf"
kill -CONT "$stuck"
expect "so none was started" count 4
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
shows() { [ "$(in_window "$1" current)" = "$2" ]; }
soon "once it runs again, it still shows its file" shows "$third" "$links"

backend=$(backend_of "$third")
in_window "$third" closeWindow
soon "closing a window ends its processes" gone "$third" "$backend"
expect "and no other" count 3

echo '{"openIn": "tab"}' >"$W/config/dpdf/config.json"
for ui in "$two" "$one"; do
    focus "$ui"
    for i in 1 2; do cp "$links" "$W/pdfs/$ui-$i.pdf"; done
    at_once "$W/pdfs/$ui-1.pdf" "$W/pdfs/$ui-2.pdf"
    for i in 1 2; do soon "a file goes to the window used last" owned_by "$ui" "$W/pdfs/$ui-$i.pdf"; done
done
expect "and starts none" count 3

focus "$two"
in_window "$two" run edit
sleep 0.5
in_window "$two" rotate
edited() { [ "$(in_window "$two" edited)" = 1 ]; }
wait_until "an unsaved change" 5 edited
dpdf kill >>"$W/out/launch.log" 2>&1 &
killing=$!
asked() { [ -n "$(in_window "$two" spot save-give-up 0.5 0.5)" ]; }
soon "ending the app stops at the window with unsaved changes" asked
sleep 0.6
shot asks
press Escape
wait "$killing"
expect "no keeps it open" [ "$?" != 0 ]
expect "with its change" edited
dpdf kill >>"$W/out/launch.log" 2>&1 &
killing=$!
all=$(pids; for ui in $(pids); do backend_of "$ui"; done)
sleep 1
click "$two" save-give-up 0.5 0.5
wait "$killing"
expect "with a yes the app ends" [ "$?" = 0 ]
soon "nothing is left running" gone $all
soon "nor in the runtime folder" nothing
APP=

started=$(date +%s%3N)
at_once "$text" "$links"
fact "     two files after a cold start: $(($(date +%s%3N) - started)) ms until both are on their way"
soon "in tabs, that makes one window" count 1
note_apps
both() { [ "$(in_window "$(pids)" paths | wc -w)" = 2 ]; }
soon "with both files" both
dpdf kill >>"$W/out/launch.log" 2>&1
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
at_once "$text" "$links"
soon "and in windows it makes two" count 2
note_apps
soon "one with the first" owned "$text"
soon "one with the second" owned "$links"
sleep 0.4
shot cold-windows
dpdf restart >>"$W/out/launch.log" 2>&1
soon "a restart closes all and starts one" count 1
note_apps
soon "with the start page" has "$(pids)" ""
in_window "$(pids)" closeWindow
soon "which closes with everything of it" nothing

echo '{"openIn": "tab"}' >"$W/config/dpdf/config.json"
for pause in 0 0.1 0.3 0.6; do
    launch "$links"
    sleep "$pause"
    timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1
    expect "ending the app $pause s after opening a file succeeds" [ "$?" = 0 ]
    soon "and leaves nothing" nothing
done
for _ in 1 2 3; do
    launch "$links"
    timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1 &
    killing=$!
    launch "$text"
    wait "$killing"
    note_apps
    soon "opening, ending and opening leaves no window out of sight" all_seen
    timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1
    expect "and the app can be ended" [ -z "$(pids)" ]
done

# Busy, the window closes before it reads of the file that arrived meanwhile.
for _ in 1 2 3; do
    launch "$links"
    soon "a window to close" owned "$links"
    note_apps
    in_window "$(pids)" closeBusy &
    asking=$!
    sleep 0.2
    launch "$text"
    wait "$asking"
    sleep 0.5
    soon "a file opened while the window closes is shown" owned "$text"
    note_apps
    timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1
    soon "with nothing left after" nothing
done

give_up() {
    dpdf kill >>"$W/out/launch.log" 2>&1 &
    killing=$!
    two=$(pids)
    soon "the next try asks about it" asked
    sleep 0.6
    click "$two" save-give-up 0.5 0.5
    wait "$killing"
    expect "and ends the app" [ "$?" = 0 ]
    soon "with everything of it" nothing
}
export DPDF_DISABLE_HOT_RELOAD=0
launch "$text"
note_apps
soon "a document is drawn" drawn
in_window "$(pids)" run edit
sleep 0.4
in_window "$(pids)" rotate
soon "and changed" changed "$(pids)" 1
echo "// changed" >>"$W/tree/shell.qml"
soon "a hot reload loses its tab" has "$(pids)" ""
timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1
expect "the app doesn't end over it" [ "$?" = 1 ]
soon "but shows it again" has "$(pids)" "$text"
soon "with its pages" drawn
shot reloaded
give_up
export DPDF_DISABLE_HOT_RELOAD=1
launch run -d --hidden
started() { [ "$(pids | wc -l)" = 1 ]; }
soon "a window can start hidden" started
note_apps
read -r id page <<<"$(dpdf ipc doc.open "path=$text" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["docId"], d["pages"][0][0])')"
dpdf ipc doc.setMode "docId=$id" mode=edit >/dev/null
dpdf ipc doc.edit "docId=$id" baseRev=1 "op={\"type\":\"pages.rotate\",\"pages\":[\"$page\"],\"by\":90}" >/dev/null
timeout 20 dpdf kill >>"$W/out/launch.log" 2>&1
expect "with changes it doesn't end either" [ "$?" = 1 ]
soon "but comes to sight" count 1
soon "with the document" has "$(pids)" "$text"
soon "and its pages" drawn
shot hidden
give_up

# a development build finds its UI by itself, as after `make run`
unset DPDF_SHELL_DIR
echo '{"openIn": "window"}' >"$W/config/dpdf/config.json"
launch "$text" "$links"
soon "two files get a window each without being told where the UI is" count 2
note_apps
DPDF_SOCKET=$(ls "$XDG_RUNTIME_DIR"/dpdf-*.sock | head -1) dpdf ipc ui.quit >>"$W/out/launch.log" 2>&1
soon "one of them closes" count 1
launch "$W/one/same.pdf"
soon "and the next file still gets one" count 2
note_apps
dpdf restart >>"$W/out/launch.log" 2>&1
soon "a restart works too" count 1
note_apps
dpdf kill >>"$W/out/launch.log" 2>&1
soon "and nothing is left" nothing
launch "$text"
soon "a last window opens" count 1
note_apps
left=$(pids)
kill -9 "$(backend_of "$left")"
soon "and ends by itself when its backend was killed" gone "$left"
APP=
finish

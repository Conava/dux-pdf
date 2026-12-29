# The compositor closes the window, as Super+Q does: with unsaved work the question comes up in the window where it is.
# headless-timeout: 120
. "$LIB"
start_app
pdf=$W/pdfs/text.pdf
dpdf "$pdf" >/dev/null 2>&1
opened() { dpdf ipc doc.open "path=$pdf" | python3 -I -c 'import json,sys; d=json.load(sys.stdin); d=d.get("result",d); print(d["docId"], d["rev"], d["pages"][0][0], d["mode"])'; }
sleep 3
read -r id rev page mode <<<"$(opened)"
dpdf ipc doc.setMode "docId=$id" mode=edit >/dev/null
dpdf ipc doc.edit "docId=$id" "baseRev=$rev" "op={\"type\":\"annot.add\",\"annots\":[{\"page\":\"$page\",\"kind\":\"note\",\"rect\":[100,100,20,20],\"color\":\"#ffd54f\",\"text\":\"held\"}]}"
sleep 1
UI=$(hyprctl clients | awk "/pid:/ { print \$2 }" | head -1)
float_window
hyprctl dispatch 'hl.dsp.window.resize({x=1200,y=850})'
sleep 1
place() { hyprctl clients | awk -v pid="${UI%% *}" '/^Window / { w = $2 } /^\tat:/ { at = $2 } /^\tsize:/ { size = $2 } /^\tfloating:/ { f = $2 } /^\tpid:/ && $2 == pid { print w, at, size, f }'; }
where=$(place)
fact "before: $where"
hyprctl dispatch 'hl.dsp.window.close({})'
sleep 2
fact "after:  $(place)"
shot close-question
[ "$(place)" = "$where" ] && fact "ok   the window stayed where it was" || fail "the window moved"
# without unsaved work the compositor's close still ends the app
dpdf ipc doc.undo "docId=$id" "baseRev=2"
sleep 1
ui=$UI
hyprctl dispatch 'hl.dsp.window.close({})'
wait_until "the app to end" 20 eval '! kill -0 $ui 2>/dev/null'
fact "ok   with nothing to ask about it closes"
finish

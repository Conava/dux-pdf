# Frames while scrolling, how soon tiles come, and that nothing stays running. HEADLESS_PDF=/path measures another file.
# headless-scale: 1.5
# headless-timeout: 240
# headless-wayland-log
pdf=${HEADLESS_PDF:-$W/pdfs/text.pdf}
load() { cut -d' ' -f1 /proc/loadavg; }
fact "load average $(load)"

open_pdf "$pdf"
pages=$(dpdf ipc doc.open "path=$pdf" | grep -c '^      "p')

# first_frame LINE SINCE: the app's first frame after that line of its log, in ms since SINCE, a time of day in ms
first_frame() {
    tail -n "+$1" "$W/out/app.log" | awk -v since="$2" -F'[]:[]' '/wl_surface#[0-9]+\.frame\(/ { ms = (($2 * 60 + $3) * 60 + $4) * 1000 - since; print int(ms < 0 ? ms + 86400000 : ms); exit }'
}
scroll() {
    ask scrollTo 2
    sleep 0.5
    from=$(wc -l <"$W/out/app.log")
    # the log's clock is UTC
    began=$(($(date +%s%3N) % 86400000))
    ask scroll 3000 10
    # read before the end, so that no pause after it counts as a gap
    sleep 9.5
    read -r count longest p99 over < <(frames "$from")
    wait_until "the end of the scroll" 5 ask_is 0 scrolling
    read -r _ _ _ _ bare most < <(ask scrollStats)
    fact "     $1: $count frames, 99th percentile of the gaps $p99 ms"
    # a pause before the first frame is no gap between two; the call takes part of this time
    speed "$1: first frame after ms" "$(first_frame "$from" "$began")" 100
    speed "$1: longest gap between frames in ms" "$longest" 33
    speed "$1: gaps over 17 ms in %" "$over" 1
    check "$1: page area without a picture in %, on average" "$bare" 1
    check "$1: the same in the worst frame" "$most" 1
}
moved() { [ "$(ask scrollY)" != "$1" ]; }
ask fit width
wait_until "sharp pages at full width" 5 ask_is 1 sharp
scroll "full width"
ask zoom 100
wait_until "sharp pages at 100 %" 5 ask_is 1 sharp
scroll "100 %"

for zoom in 100 400; do
    ask zoom "$zoom"
    wait_until "sharp pages at $zoom %" 5 ask_is 1 sharp
    ask waitStats >/dev/null
    for i in $(seq 1 15); do
        ask stop $((i % 2 ? 3000 : -3000)) 0.4
        sleep 0.4
        wait_until "sharp tiles after a stop" 5 ask_is 0 waiting
    done
    read -r n median p95 most < <(ask waitStats)
    speed "$zoom %: sharp after a stop in ms, median of $n" "$median" 150
    speed "$zoom %: 95th percentile" "$p95" 300
    for i in $(seq 1 15); do
        ask jump $(((i * 137) % (pages > 0 ? pages : 80) + 1)) sharp
        wait_until "sharp tiles after a jump" 5 ask_is 0 waiting
    done
    read -r n median p95 most < <(ask waitStats)
    fact "     $zoom %: sharp after a jump: median $median ms, 95th percentile $p95 ms, longest $most ms"
done

ask zoom 100
# far enough apart that no jump lands on pages fetched ahead by another
for i in 0 1 2 3 4; do
    ask scrollTo 1
    sleep 0.3
    ask jump $((pages > 400 ? 400 - i * 50 : pages - i * 10)) page
    wait_until "the page to show after a jump" 5 ask_is 0 waiting
done
read -r n median p95 most < <(ask waitStats)
speed "jump from page 1 to 400: page shows after ms, longest of $n" "$most" 200

pointer m 800 500
sleep 0.2
pointer m 802 500
sleep 0.3
from=$(ask scrollY)
pointer w 2
wait_until "the wheel to scroll" 3 moved "$from"
fact "ok   the wheel scrolls"

ask scrollBy 0 333
wait_until "sharp pages" 5 ask_is 1 sharp
pointer m 5 5
sleep 1.5
for zoom in 100 173; do
    ask zoom "$zoom"
    wait_until "sharp pages at $zoom %" 5 ask_is 1 sharp
    sleep 0.3
    shot "sharp-$zoom"
    { ask tiles; echo "AREA $(ask area)"; } >"$W/out/tiles-$zoom.txt"
    result=$(python3 -I "$(dirname "$LIB")/pixels.py" "$W/out/sharp-$zoom.png" <"$W/out/tiles-$zoom.txt" 2>&1)
    read -r tiles compared different <<<"$result"
    case $tiles in
    '' | *[!0-9]* | 0) fail "$zoom %: comparing the screen with the tile files: $result" ;;
    *) check "$zoom %: pixels that differ from the $tiles tile files, of $compared" "$different" 0 ;;
    esac
done

fact "     memory with workers: $(awk '/^Pss:/ { print int($2 / 1024) }' "/proc/$APP/smaps_rollup") MB backend, $(awk '/^Pss:/ { print int($2 / 1024) }' "/proc/$UI/smaps_rollup") MB window"
sleep 16
workers=$(grep -o 'engine: [0-9]* workers' "$W/out/app.log" | tail -1 | tr -dc 0-9)
check "workers after 16 s of rest" "${workers:-99}" 0
fact "     memory at rest: $(awk '/^Pss:/ { print int($2 / 1024) }' "/proc/$APP/smaps_rollup") MB backend, $(awk '/^Pss:/ { print int($2 / 1024) }' "/proc/$UI/smaps_rollup") MB window"
before=$(($(cpu_ticks "$APP") + $(cpu_ticks "$UI")))
sleep 10
after=$(($(cpu_ticks "$APP") + $(cpu_ticks "$UI")))
check "CPU at rest in %" "$(awk "BEGIN { print ($after - $before) * 100 / 10 / $(getconf CLK_TCK) }")" 0.5
check "tile files in MB" "$(du -sm "$XDG_RUNTIME_DIR"/dpdf-tiles-* | cut -f1)" 160

# The page fills the view. Beside its thumb the scroll bar is grabbed, above and below the page is.
ask zoom 400
ask scrollTo $(((pages + 1) / 2))
# past the heading, so that there is text all along the bar
ask scrollBy 0 1500
wait_until "sharp pages at 400 %" 5 ask_is 1 sharp
read -r x y _ height < <(ask thumb)
drag() {
    pointer m "$1" "$2"
    pointer s 100
    pointer d
    for i in $(seq 1 10); do
        pointer m $(($1 + $3 * i / 10)) $(($2 + $4 * i / 10))
        pointer s 12
    done
    pointer s 100
    pointer u
    sleep 0.5
}
from=$(ask scrollY)
# far enough to cross long lines, as some lines end early
drag $((x - 4)) $((y - 60)) -900 150
if ask_is 1 selected; then fact "ok   4 px beside the track: a drag selects text"; else fail "4 px beside the track: a drag selects no text"; fi
check "4 px beside the track: pixels scrolled" "$(awk -v a="$from" -v b="$(ask scrollY)" 'BEGIN { print (b > a ? b - a : a - b) }')" 0
from=$(ask scrollY)
drag $((x - 4)) $((y + height / 2)) 0 100
if awk -v a="$from" -v b="$(ask scrollY)" 'BEGIN { exit !(b > a + 500) }'; then fact "ok   4 px beside the thumb: a drag scrolls"; else fail "4 px beside the thumb: a drag doesn't scroll ($from to $(ask scrollY))"; fi
shot scrollbar

hyprctl dispatch 'hl.dsp.window.close()' >/dev/null
for _ in $(seq 1 40); do
    kill -0 "$APP" 2>/dev/null || kill -0 "$UI" 2>/dev/null || break
    sleep 0.1
done
if kill -0 "$APP" 2>/dev/null; then fail "the backend still runs 4 s after closing the window"; else fact "ok   no backend after closing the window"; fi
if kill -0 "$UI" 2>/dev/null; then fail "the window's process still runs"; else fact "ok   no window process"; fi
left=$(ls -d "$XDG_RUNTIME_DIR"/dpdf-* 2>/dev/null)
if [ -n "$left" ]; then fail "left behind: $left"; else fact "ok   no tile folder and no socket"; fi
fact "load average $(load)"
finish

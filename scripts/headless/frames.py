"""usage: frames.py LOG FIRST_LINE

Reads a WAYLAND_DEBUG=client log and takes the times of the compositor's frame callbacks: one per frame the window
committed, and a frame that came too late shows as a gap of two. Only frames requested after that
line count, or the rest before it would look like a gap. Prints the number of frames, the longest gap and the
99th percentile in ms, and the share of gaps over 17 ms in %."""
import re
import sys

asked = re.compile(r"wl_surface#\d+\.frame\(new id wl_callback#(\d+)\)")
done = re.compile(r"wl_callback#(\d+)\.done\((\d+)\)")
waiting = {}
times = []
with open(sys.argv[1], errors="replace") as log:
    for number, line in enumerate(log, 1):
        if match := asked.search(line):
            waiting[match[1]] = number
        elif (match := done.search(line)) and match[1] in waiting:
            if waiting.pop(match[1]) >= int(sys.argv[2]):
                times.append(int(match[2]))
gaps = sorted(b - a for a, b in zip(times, times[1:]))
if not gaps:
    sys.exit("no frames in the log")
late = 100 * sum(gap > 17 for gap in gaps) / len(gaps)
print(len(times), gaps[-1], gaps[len(gaps) * 99 // 100], f"{late:.2f}")

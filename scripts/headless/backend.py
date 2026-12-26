# Talks to a window's backend, for what the window itself doesn't show. usage: backend.py SOCKET COMMAND...
#   look PATH          all it tells about an open document: pages, annotations, rev, dirty and so on
#   history PATH       the same for each step that undo and redo reach, then back to where it was
#   apply PATH STEP...    "undo", "redo", "edit", "browse", "save" or an operation. @N is the id of page N, from 0
#   kill PIDS MS PATH STEP   the same for one step, and SIGKILL for PIDS that many ms after it was sent, or right after
#                      the answer when MS is "answered". Prints the answer, if there was one
#   same A B KEY=VALUE...    whether two looks that were kept in files are equal, apart from these. Needs no SOCKET, so "-"
import json
import os
import re
import signal
import socket
import sys
import time

# Enough of a long document, and quick to ask for
PAGES = 6


class Backend:
    def __init__(self, path):
        self.socket = socket.socket(socket.AF_UNIX)
        self.socket.settimeout(60)
        self.socket.connect(path)
        self.lines = self.socket.makefile("rb")
        self.lines.readline()
        self.last = 0

    def send(self, method, params):
        self.last += 1
        self.socket.sendall(json.dumps({"id": self.last, "method": method, "params": params}).encode() + b"\n")

    def answer(self):
        line = self.lines.readline()
        if not line:
            raise ConnectionError("no answer")
        return json.loads(line).get("result") or {}

    def call(self, method, **params):
        self.send(method, params)
        result = self.answer()
        if not result.get("ok"):
            sys.exit(f"{method}: {result.get('code')} {result.get('message')}")
        return result

    def document(self, path):
        found = self.call("doc.open", path=path)
        if not found["existing"]:
            self.call("doc.close", docId=found["docId"])
            sys.exit(f"{path} wasn't open")
        return found

    def look(self, path):
        found = self.document(path)
        shown = {key: found.get(key) for key in ("rev", "savedRev", "dirty", "canUndo", "canRedo", "mode", "path", "pages")}
        shown["annots"] = [
            self.call("page.info", docId=found["docId"], page=page[0])["annots"] for page in found["pages"][:PAGES]
        ]
        return shown

    def request(self, path, step):
        found = self.document(path)
        base = {"docId": found["docId"], "baseRev": found["rev"]}
        if step in ("undo", "redo"):
            return "doc." + step, base
        if step in ("edit", "browse"):
            return "doc.setMode", {"docId": found["docId"], "mode": step}
        if step == "save":
            return "doc.save", {"docId": found["docId"]}
        op = re.sub(r"@(\d+)", lambda match: found["pages"][int(match[1])][0], step)
        return "doc.edit", base | {"op": json.loads(op)}

    def history(self, path):
        states = []

        def look():
            state = self.look(path)
            del state["rev"]  # each step adds one
            states.append(state)
            return state

        undone = redone = 0
        while look()["canUndo"]:
            method, params = self.request(path, "undo")
            self.call(method, **params)
            undone += 1
        while states[-1]["canRedo"]:
            method, params = self.request(path, "redo")
            self.call(method, **params)
            redone += 1
            look()
        for _ in range(redone - undone):
            method, params = self.request(path, "undo")
            self.call(method, **params)
        return states


def same(before, after, *changes):
    with open(before) as one, open(after) as two:
        expected, found = json.load(one), json.load(two)
    for change in changes:
        key, value = change.split("=")
        expected[key] = expected[key] + int(value) if value[0] == "+" else json.loads(value)
    if expected == found:
        return
    if isinstance(expected, list):
        sys.exit(f"{len(expected)} and {len(found)} steps, different: {[i for i, (a, b) in enumerate(zip(expected, found)) if a != b]}")
    for key in expected:
        if expected[key] != found[key]:
            print(f"{key}: {str(expected[key])[:600]}\n  now {str(found[key])[:600]}")
    sys.exit(1)


def main():
    if sys.argv[2] == "same":
        return same(*sys.argv[3:])
    backend = Backend(sys.argv[1])
    command, rest = sys.argv[2], sys.argv[3:]
    if command == "look":
        print(json.dumps(backend.look(rest[0]), indent=1, sort_keys=True))
    elif command == "history":
        print(json.dumps(backend.history(rest[0]), indent=1, sort_keys=True))
    elif command == "apply":
        for step in rest[1:]:
            method, params = backend.request(rest[0], step)
            backend.call(method, **params)
    elif command == "kill":
        pids, after, path, step = rest
        method, params = backend.request(path, step)
        backend.send(method, params)
        answer = "none"
        if after == "answered":
            answer = json.dumps(backend.answer())
        else:
            time.sleep(float(after) / 1000)
        for pid in pids.split():
            os.kill(int(pid), signal.SIGKILL)
        if after != "answered":
            try:
                answer = json.dumps(backend.answer())
            except OSError:
                pass
        print(answer)


main()

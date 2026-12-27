"""A file chooser and print portal for scenarios. usage: portal.py ANSWER_FILE LOG_FILE
Each dialog takes the content of ANSWER_FILE as the chosen path; an empty or missing file means canceled. It waits
while ANSWER_FILE says "wait". The log gets a line "METHOD NAME FOLDER" per dialog. Paths in both are bytes as they are
on disk, valid UTF-8 or not.
The print dialog takes ANSWER_FILE as its settings ("key=value key=value"), with the same meaning of empty and "wait".
The file that is printed goes to "printed-N.pdf" next to the log, and the answer for it waits while ANSWER_FILE.print
says "wait". The log gets "prepare-print TITLE", "printed N" and "close" lines."""
import os
import sys
from pathlib import Path

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

ROOT = "/org/freedesktop/portal/desktop"
BYTES = "surrogateescape"
answers, log = map(Path, sys.argv[1:])


class Request(dbus.service.Object):
    closed = False

    @dbus.service.signal("org.freedesktop.portal.Request", signature="ua{sv}")
    def Response(self, code, results):
        pass

    @dbus.service.method("org.freedesktop.portal.Request")
    def Close(self):
        note("close")
        self.closed = True


def note(line):
    with log.open("a", errors=BYTES) as f:
        f.write(line + "\n")


def answer_in(file):
    return file.read_text(errors=BYTES).strip() if file.exists() else ""


class Portal(dbus.service.Object):
    printed = 0

    def ask(self, method, options, sender):
        folder = bytes(options.get("current_folder", b"")).rstrip(b"\0").decode(errors=BYTES)
        note(f"{method} {options.get('current_name', '')} {folder}")

        def results(text):
            return {"uris": dbus.Array([Path(text).as_uri()] if text else [], signature="s")}

        return self.answer(sender, options, answers, lambda text: (0 if text else 1, results(text)))

    def answer(self, sender, options, file, respond):
        handle = f"{ROOT}/request/{sender[1:].replace('.', '_')}/{options['handle_token']}"
        request = Request(self.connection, handle)

        def poll():
            text = answer_in(file)
            if text == "wait" and not request.closed:
                return True
            if not request.closed:
                code, results = respond(text)
                request.Response(dbus.UInt32(code), dbus.Dictionary(results, signature="sv"))
            request.remove_from_connection()
            return False

        GLib.timeout_add(100, poll)
        return dbus.ObjectPath(handle)

    @dbus.service.method("org.freedesktop.portal.Print", "ssa{sv}a{sv}a{sv}", "o", sender_keyword="sender")
    def PreparePrint(self, parent, title, settings, setup, options, sender=None):
        note(f"prepare-print {title}")

        def chosen(text):
            settings = dict(pair.split("=", 1) for pair in text.split())
            results = {"settings": dbus.Dictionary(settings, signature="sv"), "token": dbus.UInt32(1)}
            return (0, results) if text else (1, {})

        return self.answer(sender, options, answers, chosen)

    @dbus.service.method("org.freedesktop.portal.Print", "ssha{sv}", "o", sender_keyword="sender")
    def Print(self, parent, title, fd, options, sender=None):
        self.printed += 1
        target = log.parent / f"printed-{self.printed}.pdf"
        with os.fdopen(fd.take(), "rb") as data:
            target.with_suffix(".part").write_bytes(data.read())
        target.with_suffix(".part").rename(target)
        note(f"printed {self.printed}")
        return self.answer(sender, options, answers.with_name(answers.name + ".print"), lambda _: (0, {}))

    @dbus.service.method("org.freedesktop.portal.FileChooser", "ssa{sv}", "o", sender_keyword="sender")
    def OpenFile(self, parent, title, options, sender=None):
        return self.ask("open", options, sender)

    @dbus.service.method("org.freedesktop.portal.FileChooser", "ssa{sv}", "o", sender_keyword="sender")
    def SaveFile(self, parent, title, options, sender=None):
        return self.ask("save", options, sender)


DBusGMainLoop(set_as_default=True)
name = dbus.service.BusName("org.freedesktop.portal.Desktop", dbus.SessionBus())
portal = Portal(name, ROOT)
GLib.MainLoop().run()

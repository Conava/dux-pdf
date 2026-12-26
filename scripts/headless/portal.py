"""A file chooser portal for scenarios. usage: portal.py ANSWER_FILE LOG_FILE
Each dialog takes the content of ANSWER_FILE as the chosen path; an empty or missing file means canceled. It waits
while ANSWER_FILE says "wait". The log gets a line "METHOD NAME FOLDER" per dialog. Paths in both are bytes as they are
on disk, valid UTF-8 or not."""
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
    @dbus.service.signal("org.freedesktop.portal.Request", signature="ua{sv}")
    def Response(self, code, results):
        pass

    @dbus.service.method("org.freedesktop.portal.Request")
    def Close(self):
        pass


class Portal(dbus.service.Object):
    def ask(self, method, options, sender):
        folder = bytes(options.get("current_folder", b"")).rstrip(b"\0").decode(errors=BYTES)
        with log.open("a", errors=BYTES) as f:
            f.write(f"{method} {options.get('current_name', '')} {folder}\n")
        handle = f"{ROOT}/request/{sender[1:].replace('.', '_')}/{options['handle_token']}"
        request = Request(self.connection, handle)

        def answer():
            text = answers.read_text(errors=BYTES).strip() if answers.exists() else ""
            if text == "wait":
                return True
            results = {"uris": dbus.Array([Path(text).as_uri()] if text else [], signature="s")}
            request.Response(dbus.UInt32(0 if text else 1), dbus.Dictionary(results, signature="sv"))
            request.remove_from_connection()
            return False

        GLib.timeout_add(100, answer)
        return dbus.ObjectPath(handle)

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

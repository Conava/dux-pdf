"""A file manager for scenarios. usage: filemanager.py LOG_FILE
The log gets a line for each file that it is asked to show."""
import sys

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

NAME = "org.freedesktop.FileManager1"


class FileManager(dbus.service.Object):
    @dbus.service.method(NAME, "ass", "")
    def ShowItems(self, uris, startup_id):
        with open(sys.argv[1], "a") as log:
            log.writelines(f"{uri}\n" for uri in uris)


DBusGMainLoop(set_as_default=True)
name = dbus.service.BusName(NAME, dbus.SessionBus())
manager = FileManager(name, "/org/freedesktop/FileManager1")
GLib.MainLoop().run()

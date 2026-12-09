"""Select the disposable fixture on the witness's private D-Bus session."""
from pathlib import Path
import sys

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

desktop = "/org/freedesktop/portal/desktop"
request_interface = "org.freedesktop.portal.Request"
folder = Path(sys.argv[1]).resolve(strict=True)
if folder.name != "extension-create" or not (folder / "manifest.json").is_file():
    raise SystemExit("Expected the extension-create fixture")


class Request(dbus.service.Object):
    @dbus.service.signal(request_interface, signature="ua{sv}")
    def Response(self, result, details):
        pass

    @dbus.service.method(request_interface, in_signature="", out_signature="")
    def Close(self):
        self.remove_from_connection()

    def select(self):
        self.Response(0, {"uris": dbus.Array([folder.as_uri()], signature="s")})
        return False


class FolderChooser(dbus.service.Object):
    @dbus.service.method("org.freedesktop.portal.FileChooser", in_signature="ssa{sv}",
                         out_signature="o", sender_keyword="sender", connection_keyword="connection")
    def OpenFile(self, parent, title, options, sender=None, connection=None):
        if not parent.startswith("x11:") or not options.get("directory"):
            raise dbus.exceptions.DBusException("Only the scratch directory chooser is supported")
        caller = sender[1:].replace(".", "_")
        handle = f"{desktop}/request/{caller}/{options['handle_token']}"
        request = Request(connection, handle)
        GLib.timeout_add(100, request.select)
        return dbus.ObjectPath(handle)


DBusGMainLoop(set_as_default=True)
private_bus = dbus.SessionBus()
name = dbus.service.BusName("org.freedesktop.portal.Desktop", bus=private_bus, do_not_queue=True)
chooser = FolderChooser(name, desktop)
print("ready", flush=True)
GLib.MainLoop().run()

"""Click a control on the fixed-size Gormlin window on the witness display."""
import ctypes as C
import os
import re
import subprocess
import sys

display, offset_x, offset_y = sys.argv[1:]
if not re.fullmatch(r":(?:9\d|10\d)", display):
    raise SystemExit("Expected the harness Xvfb display")
tree = subprocess.check_output(["xwininfo", "-display", display, "-root", "-tree"], text=True)
window = re.search(r'0x[0-9a-f]+ "Gormlin".*?1024x768[+-]\d+[+-]\d+\s+([+-]\d+)([+-]\d+)', tree)
if not window:
    raise SystemExit("The 1024x768 Gormlin witness window was not observed on " + display)

x11 = C.CDLL("libX11.so.6")
xtst = C.CDLL("libXtst.so.6")
x11.XOpenDisplay.argtypes = [C.c_char_p]
x11.XOpenDisplay.restype = C.c_void_p
x11.XSync.argtypes = [C.c_void_p, C.c_int]
x11.XCloseDisplay.argtypes = [C.c_void_p]
xtst.XTestFakeMotionEvent.argtypes = [C.c_void_p, C.c_int, C.c_int, C.c_int, C.c_ulong]
xtst.XTestFakeButtonEvent.argtypes = [C.c_void_p, C.c_uint, C.c_int, C.c_ulong]
connection = x11.XOpenDisplay(os.fsencode(display))
if not connection:
    raise SystemExit("Could not open witness display")

try:
    x = int(window.group(1)) + int(offset_x)
    y = int(window.group(2)) + int(offset_y)
    xtst.XTestFakeMotionEvent(connection, 0, x, y, 0)
    xtst.XTestFakeButtonEvent(connection, 1, True, 0)
    xtst.XTestFakeButtonEvent(connection, 1, False, 0)
    x11.XSync(connection, False)
finally:
    x11.XCloseDisplay(connection)

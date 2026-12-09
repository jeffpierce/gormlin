"""Sample the witness Gormlin window and the host log on one monotonic clock.

Usage: nocdp-canvas-sampler.py <display> <out-dir> <host-log> <points-json> <max-seconds>

Every ~60 ms it captures the 1024x768 Gormlin window with xwd, reads the colour at
each named window-relative point, and writes one `frame` line to timeline.jsonl.
A frame whose colours differ from the previous frame is also saved as
frames/frame-NNNNN.png (at most 600). New host log lines that concern the browser
are written as `log` lines with the same clock, so a reader can say which colour
the pane showed between two receipts. SIGTERM ends it.
"""
import json
import os
import re
import signal
import subprocess
import sys
import time
import zlib
from struct import pack, unpack_from

display, out_dir, log_path, points_json, max_seconds = sys.argv[1:6]
if not re.fullmatch(r":(?:9\d|10\d)", display):
    raise SystemExit("Expected the harness Xvfb display")
points = json.loads(points_json)
frames_dir = os.path.join(out_dir, "frames")
os.makedirs(frames_dir, exist_ok=True)
stop = False


def on_term(*_):
    global stop
    stop = True


signal.signal(signal.SIGTERM, on_term)
signal.signal(signal.SIGINT, on_term)

tree = subprocess.check_output(["xwininfo", "-display", display, "-root", "-tree"], text=True)
window = re.search(r'(0x[0-9a-f]+) "Gormlin".*?1024x768[+-]\d+[+-]\d+', tree)
if not window:
    raise SystemExit("The 1024x768 Gormlin witness window was not observed on " + display)
window_id = window.group(1)

LOG_KEEP = re.compile(r'"msg":"(?:cef\.page_canvas[^"]*|cef\.renderer[^"]*|cef\.close[^"]*|browser [^"]*|'
                      r'[^"]*navigation[^"]*|[^"]*document[^"]*|[^"]*load[^"]*)"', re.I)


def png(path, capture, header_size, colors, width, height, stride):
    offset = header_size + colors * 12
    rows = bytearray()
    for y in range(height):
        line = capture[offset + stride * y:offset + stride * y + width * 4]
        rgb = bytearray(width * 3)
        rgb[0::3], rgb[1::3], rgb[2::3] = line[2::4], line[1::4], line[0::4]
        rows.extend(b"\0" + rgb)

    def chunk(kind, data):
        return pack(">I", len(data)) + kind + data + pack(">I", zlib.crc32(kind + data))

    with open(path, "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)) +
                chunk(b"IDAT", zlib.compress(bytes(rows), 1)) + chunk(b"IEND", b""))


timeline = open(os.path.join(out_dir, "timeline.jsonl"), "a", buffering=1)
log_offset = os.path.getsize(log_path) if os.path.exists(log_path) else 0
log_inode = os.stat(log_path).st_ino if os.path.exists(log_path) else None
pending = b""
started = time.monotonic()
frame_no = saved = 0
last = None
timeline.write(json.dumps({"kind": "start", "t": started, "wall": time.time(), "window": window_id,
                           "points": points}) + "\n")
while not stop and time.monotonic() - started < float(max_seconds):
    t = time.monotonic()
    wall = time.time()
    capture = subprocess.run(["xwd", "-display", display, "-id", window_id, "-silent"],
                             capture_output=True, timeout=5).stdout
    if len(capture) > 100:
        fields = unpack_from(">25I", capture)
        header_size, width, height, stride, colors = fields[0], fields[4], fields[5], fields[12], fields[19]
        base = header_size + colors * 12
        px = {}
        for name, x, y in points:
            if 0 <= x < width and 0 <= y < height:
                o = base + y * stride + x * 4
                px[name] = "#%02x%02x%02x" % (capture[o + 2], capture[o + 1], capture[o])
        row = {"kind": "frame", "t": t, "wall": wall, "n": frame_no, "px": px}
        if px != last and saved < 600:
            name = "frame-%05d.png" % frame_no
            png(os.path.join(frames_dir, name), capture, header_size, colors, width, height, stride)
            row["png"] = "frames/" + name
            saved += 1
        last = px
        timeline.write(json.dumps(row) + "\n")
        frame_no += 1
    if os.path.exists(log_path):
        st = os.stat(log_path)
        if st.st_ino != log_inode or st.st_size < log_offset:
            # The host rotated its log into a .gz segment: the new file starts from zero.
            timeline.write(json.dumps({"kind": "log_rotated", "t": time.monotonic(), "old_offset": log_offset}) + "\n")
            log_inode, log_offset, pending = st.st_ino, 0, b""
        with open(log_path, "rb") as f:
            f.seek(log_offset)
            data = f.read()
        log_offset += len(data)
        pending += data
        *lines, pending = pending.split(b"\n")
        seen = time.monotonic()
        for line in lines:
            text = line.decode("utf-8", "replace")
            if LOG_KEEP.search(text):
                try:
                    timeline.write(json.dumps({"kind": "log", "t": seen, "rec": json.loads(text)}) + "\n")
                except ValueError:
                    pass
    time.sleep(max(0.0, 0.06 - (time.monotonic() - t)))
timeline.write(json.dumps({"kind": "stop", "t": time.monotonic(), "frames": frame_no, "saved": saved}) + "\n")

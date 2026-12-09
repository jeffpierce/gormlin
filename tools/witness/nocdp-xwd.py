"""Convert witness Xvfb's 24-bit TrueColor XWD to a viewable PNG."""
from pathlib import Path
from struct import pack, unpack_from
import sys
import zlib

def png_chunk(kind, data):
    return pack(">I", len(data)) + kind + data + pack(">I", zlib.crc32(kind + data))

for filename in sys.argv[1:]:
    source = Path(filename)
    capture = source.read_bytes()
    fields = unpack_from(">25I", capture)
    header_size, version, xformat, depth, width, height = fields[:6]
    byte_order, pixel_bits, stride = fields[7], fields[11], fields[12]
    masks, colors = fields[14:17], fields[19]
    if (version, xformat, depth, byte_order, pixel_bits, masks) != (
        7, 2, 24, 0, 32, (0xff0000, 0xff00, 0xff)
    ):
        raise ValueError(f"Unexpected Xvfb capture format in {source}: {fields}")
    offset = header_size + colors * 12
    rows = bytearray()
    for y in range(height):
        line = capture[offset + stride * y:offset + stride * y + width * 4]
        rgb = bytearray(width * 3)
        rgb[0::3], rgb[1::3], rgb[2::3] = line[2::4], line[1::4], line[0::4]
        rows.extend(b"\0" + rgb)
    source.with_suffix(".png").write_bytes(b"\x89PNG\r\n\x1a\n" +
        png_chunk(b"IHDR", pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)) +
        png_chunk(b"IDAT", zlib.compress(rows)) + png_chunk(b"IEND", b""))

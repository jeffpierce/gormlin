//go:build darwin

#include <stddef.h>
#include <stdint.h>

/* Explicit conversion keeps CEF UTF-16 paths correct for non-ASCII homes.
 * Return the number of output units, or -1 for malformed/oversized input. */
int shim_utf16_to_utf8(const unsigned short* src, int len, char* dst, int cap) {
  int i = 0, n = 0;
  if (src == NULL || dst == NULL || cap <= 0 || len < 0) return -1;
  while (i < len) {
    uint32_t c = src[i++];
    if (c >= 0xD800 && c <= 0xDBFF) {
      uint32_t low;
      if (i == len) return -1;
      low = src[i++];
      if (low < 0xDC00 || low > 0xDFFF) return -1;
      c = 0x10000u + ((c - 0xD800u) << 10) + (low - 0xDC00u);
    } else if (c >= 0xDC00 && c <= 0xDFFF) {
      return -1;
    }
    if (c < 0x80) {
      if (n + 1 >= cap) return -1;
      dst[n++] = (char)c;
    } else if (c < 0x800) {
      if (n + 2 >= cap) return -1;
      dst[n++] = (char)(0xC0u | (c >> 6));
      dst[n++] = (char)(0x80u | (c & 0x3Fu));
    } else if (c < 0x10000) {
      if (n + 3 >= cap) return -1;
      dst[n++] = (char)(0xE0u | (c >> 12));
      dst[n++] = (char)(0x80u | ((c >> 6) & 0x3Fu));
      dst[n++] = (char)(0x80u | (c & 0x3Fu));
    } else {
      if (n + 4 >= cap) return -1;
      dst[n++] = (char)(0xF0u | (c >> 18));
      dst[n++] = (char)(0x80u | ((c >> 12) & 0x3Fu));
      dst[n++] = (char)(0x80u | ((c >> 6) & 0x3Fu));
      dst[n++] = (char)(0x80u | (c & 0x3Fu));
    }
  }
  dst[n] = 0;
  return n;
}

int shim_utf8_to_utf16(const char* src, unsigned short* dst, int cap) {
  int n = 0;
  const unsigned char* p = (const unsigned char*)src;
  if (p == NULL || dst == NULL || cap <= 0) return -1;
  while (*p != 0) {
    uint32_t c;
    if (*p < 0x80) c = *p++;
    else if ((*p & 0xE0u) == 0xC0u && (p[1] & 0xC0u) == 0x80u) {
      c = ((uint32_t)(p[0] & 0x1Fu) << 6) | (p[1] & 0x3Fu);
      if (c < 0x80) return -1;
      p += 2;
    } else if ((*p & 0xF0u) == 0xE0u && p[1] && p[2] &&
               (p[1] & 0xC0u) == 0x80u && (p[2] & 0xC0u) == 0x80u) {
      c = ((uint32_t)(p[0] & 0x0Fu) << 12) |
          ((uint32_t)(p[1] & 0x3Fu) << 6) | (p[2] & 0x3Fu);
      if (c < 0x800 || (c >= 0xD800 && c <= 0xDFFF)) return -1;
      p += 3;
    } else if ((*p & 0xF8u) == 0xF0u && p[1] && p[2] && p[3] &&
               (p[1] & 0xC0u) == 0x80u && (p[2] & 0xC0u) == 0x80u &&
               (p[3] & 0xC0u) == 0x80u) {
      c = ((uint32_t)(p[0] & 7u) << 18) |
          ((uint32_t)(p[1] & 0x3Fu) << 12) |
          ((uint32_t)(p[2] & 0x3Fu) << 6) | (p[3] & 0x3Fu);
      if (c < 0x10000 || c > 0x10FFFF) return -1;
      p += 4;
    } else return -1;
    if (c < 0x10000) {
      if (n + 1 >= cap) return -1;
      dst[n++] = (unsigned short)c;
    } else {
      c -= 0x10000;
      if (n + 2 >= cap) return -1;
      dst[n++] = (unsigned short)(0xD800u | (c >> 10));
      dst[n++] = (unsigned short)(0xDC00u | (c & 0x3FFu));
    }
  }
  dst[n] = 0;
  return n;
}

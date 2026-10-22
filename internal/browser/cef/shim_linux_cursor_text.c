//go:build linux

#include <limits.h>
#include <stdint.h>
#include <stdlib.h>

int shim_linux_utf8_boundaries(const char* text, int bytes,
                               int** offsets, int* count) {
  if (!text || bytes < 0 || !offsets || !count ||
      (size_t)bytes + 1 > SIZE_MAX / sizeof(int)) return 0;
  int* result = (int*)malloc(((size_t)bytes + 1) * sizeof(int));
  if (!result) return 0;
  int i = 0, n = 0;
  while (i < bytes) {
    unsigned char lead = (unsigned char)text[i];
    int width = lead < 0x80 ? 1 :
        lead >= 0xc2 && lead <= 0xdf ? 2 :
        lead >= 0xe0 && lead <= 0xef ? 3 :
        lead >= 0xf0 && lead <= 0xf4 ? 4 : 0;
    if (!width || width > bytes - i) { free(result); return 0; }
    for (int j = 1; j < width; ++j)
      if (((unsigned char)text[i + j] & 0xc0) != 0x80) {
        free(result); return 0;
      }
    if ((lead == 0xe0 && (unsigned char)text[i + 1] < 0xa0) ||
        (lead == 0xed && (unsigned char)text[i + 1] >= 0xa0) ||
        (lead == 0xf0 && (unsigned char)text[i + 1] < 0x90) ||
        (lead == 0xf4 && (unsigned char)text[i + 1] > 0x8f)) {
      free(result); return 0;
    }
    result[n++] = i;
    i += width;
  }
  result[n] = bytes;
  *offsets = result; *count = n;
  return 1;
}

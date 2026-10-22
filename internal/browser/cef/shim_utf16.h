#ifndef GORMLIN_CEF_SHIM_UTF16_H
#define GORMLIN_CEF_SHIM_UTF16_H

/* CEF strings are UTF-16 on every platform. Windows wchar_t is 16-bit, but
 * macOS and Linux wchar_t are 32-bit; casting L"..." corrupts scheme names,
 * response headers, and renderer bootstrap scripts on those platforms. */
#if defined(_WIN32)
#define SHIM_UTF16_LITERAL(text) ((const unsigned short*)L##text)
#else
#define SHIM_UTF16_LITERAL(text) ((const unsigned short*)u##text)
#endif
static inline int shim_utf16_length(const unsigned short* text) {
  int n = 0;
  if (text != NULL) while (text[n] != 0) n++;
  return n;
}

#endif

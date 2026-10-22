//go:build windows

#include "shim_internal.h"
#include "shim_context_menu_font.h"

extern int goCefMenuFont(unsigned char** body, int* body_len);

static int attempted, status, font_error;
static void* font_bytes;
static HANDLE font_resource;

void shim_menu_ensure_font(void) {
  int length = 0;
  DWORD faces = 0;
  unsigned char* bytes = NULL;
  int lookup;
  if (attempted) return;
  attempted = 1;
  lookup = goCefMenuFont(&bytes, &length);
  if (lookup != 1 || bytes == NULL || length <= 0) {
    status = lookup < 0 ? lookup : -1;
    return;
  }
  SetLastError(0);
  font_resource = AddFontMemResourceEx(bytes, (DWORD)length, NULL, &faces);
  if (font_resource == NULL || faces == 0) {
    status = -5;
    font_error = (int)GetLastError();
    free(bytes);
    return;
  }
  status = 1;
  font_bytes = bytes; /* GDI requires the bytes for the font lifetime. */
}

int shim_menu_font_status(int* winerr) {
  if (winerr != NULL) *winerr = font_error;
  return status;
}

//go:build windows || darwin || linux

/* Origin pins for the two Gormlin-owned documents: the shell
 * (gormlin://shell/) and the hidden control page (chrome://extensions). */

#include "shim_internal.h"
#include <time.h>

int shim_utf16_has_prefix(const unsigned short* s, int len, const char* prefix) {
  int i, n = (int)strlen(prefix);
  if (s == NULL || len < n) return 0;
  for (i = 0; i < n; i++)
    if (s[i] != (unsigned short)(unsigned char)prefix[i]) return 0;
  return 1;
}

int shim_frame_url_has_prefix(cef_frame_t* frame, const char* prefix) {
  cef_string_userfree_t url;
  int match;
  if (frame == NULL || frame->get_url == NULL) return 0;
  url = frame->get_url(frame);
  if (url == NULL) return 0;
  match = shim_utf16_has_prefix((const unsigned short*)url->str,
                                (int)url->length, prefix);
  p_cef_string_userfree_utf16_free((void*)url);
  return match;
}

unsigned long long shim_now_ms(void) {
#if defined(_WIN32)
  return (unsigned long long)GetTickCount64();
#else
  struct timespec ts;
  clock_gettime(CLOCK_MONOTONIC, &ts);
  return (unsigned long long)ts.tv_sec * 1000u + (unsigned long long)ts.tv_nsec / 1000000u;
#endif
}

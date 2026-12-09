//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include <stdio.h>
#include <string.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);

int shim_branding_worker_build_script(char* out, size_t capacity) {
  char build[128], suffix[160];
  if (!goCefBrandBuildVersion(build, sizeof(build))) return 0;
  int n = snprintf(suffix, sizeof(suffix), " Gormlin/%s", build);
  return n > 0 && n < (int)sizeof(suffix) &&
         shim_branding_build_script(suffix, out, capacity);
}

static size_t skip_trivia(const unsigned char* s, size_t n, size_t p,
                          int* newline) {
  if (p == 0 && n >= 2 && s[0] == '#' && s[1] == '!') {
    p = 2;
    while (p < n && s[p] != '\r' && s[p] != '\n') p++;
    if (p < n) *newline = 1;
  }
  while (p < n) {
    if (s[p] == ' ' || s[p] == '\t' || s[p] == '\r' || s[p] == '\n' ||
        s[p] == '\f' || s[p] == '\v') {
      if (s[p] == '\r' || s[p] == '\n') *newline = 1;
      p++;
    } else if (p + 1 < n && s[p] == '/' && s[p + 1] == '/') {
      p += 2;
      while (p < n && s[p] != '\r' && s[p] != '\n') p++;
      if (p < n) *newline = 1;
    } else if (p + 1 < n && s[p] == '/' && s[p + 1] == '*') {
      p += 2;
      while (p + 1 < n && !(s[p] == '*' && s[p + 1] == '/')) {
        if (s[p] == '\r' || s[p] == '\n') *newline = 1;
        p++;
      }
      p = p + 1 < n ? p + 2 : n;
    } else break;
  }
  return p;
}

size_t shim_branding_worker_directive_end(const unsigned char* s, size_t n) {
  size_t p = n >= 3 && s[0] == 0xef && s[1] == 0xbb && s[2] == 0xbf ? 3 : 0;
  for (;;) {
    int newline = 0;
    size_t start = skip_trivia(s, n, p, &newline), q;
    unsigned char quote;
    if (start >= n || (s[start] != '\'' && s[start] != '"')) return start;
    quote = s[start];
    q = start + 1;
    while (q < n && s[q] != quote) {
      if (s[q] == '\\' && q + 1 < n) q += 2;
      else if (s[q] == '\r' || s[q] == '\n') return start;
      else q++;
    }
    if (q >= n) return start;
    q++;
    newline = 0;
    q = skip_trivia(s, n, q, &newline);
    if (q < n && s[q] == ';') { p = q + 1; continue; }
    if (q == n || (newline && strchr("([.+-*/%?!,=<>|&^", s[q]) == NULL))
      { p = q; continue; }
    return start;
  }
}

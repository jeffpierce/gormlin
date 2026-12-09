//go:build windows || darwin || linux

#include "shim_internal.h"
#include <string.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);

static const char worker_template[] =
    "(()=>{const s=' Gormlin/{BUILD}',n=self.navigator,u=n.userAgent,d=n.userAgentData;"
    "if(!u||!d)return false;const m=(d.brands.find(x=>x.brand==='Chromium')||{}).version;"
    "if(!m)return false;const add=(a,v)=>!Array.isArray(a)||a.some(x=>x.brand==='Gormlin Chromium')?a:[...a,{brand:'Gormlin Chromium',version:v}];"
    "const native=d.getHighEntropyValues.bind(d),w=new Proxy(d,{get(t,k){"
    "if(k==='brands')return add(t.brands,m);if(k==='getHighEntropyValues')return async h=>{"
    "const q=Array.from(h||[]),v=await native([...new Set([...q,'uaFullVersion'])]),r={...v,brands:add(v.brands||t.brands,m)};"
    "if(q.includes('fullVersionList')){const f=v.uaFullVersion||(v.fullVersionList.find(x=>x.brand==='Chromium')||{}).version;"
    "if(f)r.fullVersionList=add(v.fullVersionList,f)}if(!q.includes('uaFullVersion'))delete r.uaFullVersion;return r};"
    "return Reflect.get(t,k,t)}});Object.defineProperty(n,'userAgentData',{configurable:true,get:()=>w});"
    "Object.defineProperty(n,'userAgent',{configurable:true,get:()=>u.endsWith(s)?u:u+s});return true})()";

int shim_branding_worker_build_script(char* out, size_t capacity) {
  char build[128];
  const char* mark = strstr(worker_template, "{BUILD}");
  size_t before, after, i;
  if (!goCefBrandBuildVersion(build, sizeof(build)) || mark == NULL) return 0;
  for (i = 0; build[i]; i++)
    if (!((build[i] >= 'a' && build[i] <= 'z') ||
          (build[i] >= 'A' && build[i] <= 'Z') ||
          (build[i] >= '0' && build[i] <= '9') || build[i] == '.' ||
          build[i] == '-' || build[i] == '_' || build[i] == '+')) return 0;
  before = (size_t)(mark - worker_template);
  after = strlen(mark + 7);
  if (before + i + after + 1 > capacity) return 0;
  memcpy(out, worker_template, before);
  memcpy(out + before, build, i);
  memcpy(out + before + i, mark + 7, after + 1);
  return 1;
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

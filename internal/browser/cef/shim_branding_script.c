//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include <string.h>

/* userAgent is wrapped before, and independently of, userAgentData: an
 * insecure context exposes no userAgentData ([SecureContext]) but its requests
 * still carry the branded User-Agent header. */
int shim_branding_build_script(const char* suffix, char* code,
                               size_t capacity) {
  static const char template[] =
      "(()=>{const s='{SUFFIX}',n=navigator,p=Object.getPrototypeOf(n);"
      "const add=(a,v)=>Array.isArray(a)&&!a.some(x=>x.brand==='Gormlin Chromium')?"
      "Object.freeze([...a,{brand:'Gormlin Chromium',version:v}]):a;"
      "const ud=Object.getOwnPropertyDescriptor(p,'userAgentData'),"
      "ua=Object.getOwnPropertyDescriptor(p,'userAgent');"
      "if(!ua||!ua.get)return false;"
      "const userAgent=new Proxy(ua.get,{apply(g,r,a){const v=Reflect.apply(g,r,a);"
      "return v.endsWith(s)?v:v+s}});"
      "Object.defineProperty(p,'userAgent',{...ua,get:userAgent});"
      "if(!ud||!ud.get)return true;"
      "const cache=new WeakMap(),getter=new Proxy(ud.get,{apply(g,r,a){const d=Reflect.apply(g,r,a);"
      "if(cache.has(d))return cache.get(d);const major=(d.brands.find(x=>x.brand==='Chromium')||{}).version;"
      "if(!major)return d;const methods=new WeakMap(),wrapped=new Proxy(d,{get(t,k){"
      "if(k==='brands')return add(t.brands,major);const v=Reflect.get(t,k,t);"
      "if(typeof v!=='function')return v;if(methods.has(v))return methods.get(v);"
      "const m=new Proxy(v,{apply(f,_r,args){if(k==='getHighEntropyValues')"
      "return Reflect.apply(f,t,[[...new Set([...Array.from(args[0]||[]),'uaFullVersion'])]])"
      ".then(x=>{const q=Array.from(args[0]||[]),o={...x,brands:add(x.brands||t.brands,major)};"
      "if(q.includes('fullVersionList')){const z=x.uaFullVersion||"
      "(x.fullVersionList.find(y=>y.brand==='Chromium')||{}).version;"
      "if(z)o.fullVersionList=add(x.fullVersionList,z)}"
      "if(!q.includes('uaFullVersion'))delete o.uaFullVersion;return o});"
      "const o=Reflect.apply(f,t,args);if(k==='toJSON'&&o&&Array.isArray(o.brands))"
      "o.brands=add(o.brands,major);return o}});methods.set(v,m);return m}});"
      "cache.set(d,wrapped);return wrapped}});"
      "Object.defineProperty(p,'userAgentData',{...ud,get:getter});return true})()";
  const char* marker = strstr(template, "{SUFFIX}");
  size_t prefix, suffix_len, after;
  if (marker == NULL || suffix == NULL || strncmp(suffix, " Gormlin/", 9) != 0)
    return 0;
  for (size_t i = 9; suffix[i]; i++)
    if (!((suffix[i] >= 'a' && suffix[i] <= 'z') ||
          (suffix[i] >= 'A' && suffix[i] <= 'Z') ||
          (suffix[i] >= '0' && suffix[i] <= '9') || suffix[i] == '.' ||
          suffix[i] == '-' || suffix[i] == '_' || suffix[i] == '+')) return 0;
  prefix = (size_t)(marker - template);
  suffix_len = strlen(suffix);
  after = strlen(marker + 8);
  if (prefix + suffix_len + after + 1 > capacity) return 0;
  memcpy(code, template, prefix);
  memcpy(code + prefix, suffix, suffix_len);
  memcpy(code + prefix + suffix_len, marker + 8, after + 1);
  return 1;
}
